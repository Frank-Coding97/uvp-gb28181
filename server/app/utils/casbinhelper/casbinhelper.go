package casbinhelper

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/common"
	"uvplatform.com/uvp-gb28181/app/utils/logging"

	"github.com/casbin/casbin/v2"
	"github.com/casbin/casbin/v2/model"
	"github.com/casbin/casbin/v2/util"
	gormadapter "github.com/casbin/gorm-adapter/v3"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// 定义前缀常量
const (
	UserPrefix   = "user_"
	RolePrefix   = "role_"
	DomainPrefix = "domain_" // 添加域前缀常量
)

// CasbinService Casbin服务
// 实现 app.CasbinInterf 接口
type CasbinHelper struct {
	enforcer          *casbin.Enforcer
	policyUnavailable error
	policyMu          sync.RWMutex
	reloadMu          sync.Mutex
	reloadState       *policyReloadState
}

type policyReloadState struct {
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

// 编译时检查是否实现了接口
var _ app.CasbinInterf = (*CasbinHelper)(nil)

// NewCasbinService 创建Casbin服务实例
func NewCasbinHelper() *CasbinHelper {
	return &CasbinHelper{}
}

// Close 关闭CasbinHelper，释放资源
func (s *CasbinHelper) Close() {
	s.StopAutoLoadPolicy()
}

// InitCasbin 初始化Casbin
func (s *CasbinHelper) InitCasbin(db *gorm.DB, config string) error {
	m, err := model.NewModelFromString(config)
	if err != nil {
		return fmt.Errorf("failed to create model: %v", err)
	}

	// 首先检查数据库连接是否正常
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("failed to get database instance: %v", err)
	}

	// 检查数据库连接是否正常
	if err = sqlDB.Ping(); err != nil {
		return fmt.Errorf("database connection is not alive: %v", err)
	}

	// 创建Casbin适配器
	tablePrefix := app.ConfigYml.GetString("casbin.tableprefix")
	tableName := app.ConfigYml.GetString("casbin.tablename")
	// 禁用自动迁移，避免SQL Server因索引导致ALTER失败
	//gormadapter.TurnOffAutoMigrate(db)
	adapter, err := gormadapter.NewAdapterByDBUseTableName(db, tablePrefix, tableName)
	if err != nil {
		return fmt.Errorf("failed to create Casbin adapter: %v\nTable: %s%s", err, tablePrefix, tableName)
	}

	// 创建Casbin执行器，使用数据库适配器
	enforcer, err := casbin.NewEnforcer(m, adapter)
	if err != nil {
		return fmt.Errorf("failed to create enforcer: %v", err)
	}

	// 为角色关系(g)启用域模式匹配
	enforcer.AddNamedDomainMatchingFunc("g", "KeyMatch2", util.KeyMatch2)

	// 加载策略
	err = enforcer.LoadPolicy()
	if err != nil {
		return fmt.Errorf("failed to load policy: %v", err)
	}

	// Re-initialization is supported: finish the previous reload goroutine
	// before replacing the enforcer it captured. A failed new initialization
	// therefore leaves the existing helper running unchanged.
	s.StopAutoLoadPolicy()
	s.policyMu.Lock()
	s.enforcer = enforcer
	s.policyUnavailable = nil
	s.policyMu.Unlock()

	// 启动定期重载策略的goroutine
	s.startAutoLoadPolicy()

	return nil
}

func (s *CasbinHelper) PrefixUser(userID uint) string {
	return fmt.Sprintf("%s%d", UserPrefix, userID)
}

func (s *CasbinHelper) PrefixRole(roleID uint) string {
	return fmt.Sprintf("%s%d", RolePrefix, roleID)
}

// PrefixDomain 为域ID添加域前缀
func (s *CasbinHelper) PrefixDomain(domainID uint) string {
	return fmt.Sprintf("%s%d", DomainPrefix, domainID)
}

func (s *CasbinHelper) HandlerDomain(domain []string) []string {
	if len(domain) > 0 {
		return domain
	}
	return []string{"*"}
}

// Enforce 检查权限
func (s *CasbinHelper) Enforce(sub, obj, act string, domain ...string) (bool, error) {
	s.policyMu.RLock()
	defer s.policyMu.RUnlock()
	if s.policyUnavailable != nil {
		return false, s.policyUnavailable
	}
	if s.enforcer == nil {
		return false, fmt.Errorf("casbin enforcer not initialized")
	}
	// 统一使用HandlerDomain处理域参数
	domains := s.HandlerDomain(domain)
	return s.enforcer.Enforce(sub, obj, act, domains[0])
}

// GetEnforcer 获取Casbin执行器。返回值仅用于兼容；调用者不能绕过 helper
// 并发读写执行器，应使用 helper 的权限、策略和重载方法。
func (s *CasbinHelper) GetEnforcer() *casbin.Enforcer {
	s.policyMu.RLock()
	defer s.policyMu.RUnlock()
	return s.enforcer
}

// CasbinMiddleware Casbin权限中间件
func (s *CasbinHelper) CasbinMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestContext := context.Background()
		if c.Request != nil {
			requestContext = c.Request.Context()
		}
		logger := app.Log(requestContext).Named("casbin")

		// 从上下文中获取用户ID
		userID := common.GetCurrentUserID(c)
		if userID == 0 {
			// 403 禁止访问
			c.JSON(http.StatusForbidden, gin.H{"message": "user ID not found"})
			c.Abort()
			return
		}

		// 检查是否需要跳过权限检查
		notCheckUsers := app.ConfigYml.GetUintSlice("server.notcheckuser")
		for _, uid := range notCheckUsers {
			if userID == uid {
				c.Next()
				return
			}
		}

		// 获取请求路径和方法
		path := c.Request.URL.Path
		route := c.FullPath()
		method := c.Request.Method

		// 使用带前缀的用户ID进行权限检查
		userSubject := s.PrefixUser(userID)
		domain := ""
		var ok bool
		var err error

		// ⛔ 降为 DEBUG，别改回 INFO：这是**每个请求**都要打一条的"检查开始"流水，
		//   不是事件。实测一份 1025 行的现场日志里 705 行（69%）都是它 ——
		//   现场翻日志时满屏权限检查，真正要查的失败记录被埋掉，观感就是
		//   「出问题了日志里什么都没有」。授权**拒绝**和**检查出错**各有自己的
		//   事件（denied / check_failed，见下），排障该看那两条。
		logger.Debug("Permission check",
			zap.String("event", "casbin.permission.check"),
			zap.String("user_id", userSubject),
			zap.String("route", route),
			zap.String("method", method))
		ok, err = s.Enforce(userSubject, path, method, domain)

		if err != nil {
			logger.Warn("Permission check error",
				zap.String("event", "casbin.permission.check_failed"),
				zap.String("user_id", userSubject), zap.String("route", route),
				zap.String("method", method),
				logging.Error(err))
			// 500 服务器内部错误
			c.JSON(http.StatusInternalServerError, gin.H{"message": "权限检查时出现错误"})
			c.Abort()
			return
		}

		// INFO 而非 WARN：授权拒绝是**系统按设计做对了**——用户没有这个权限，返回 403，
		// 与"这个路由不存在"一样不需要运维动作。判据②问"看到它要做什么"，没有人会去
		// "修"一个用户缺权限（那要走角色配置，走的是另一条日志）。
		// 权限**检查本身出错**（上一支，casbin 返回 err）才是 WARN，两者别混。
		if !ok {
			logger.Info("Permission denied",
				zap.String("event", "casbin.permission.denied"),
				zap.String("user_id", userSubject),
				zap.String("route", route),
				zap.String("method", method))
			// 403 禁止访问
			c.JSON(http.StatusForbidden, gin.H{"message": "您没有权限访问此资源"})
			c.Abort()
			return
		}

		c.Next()
	}
}

// AddRolesForUserByID 为用户ID添加多个角色（带前缀）
func (s *CasbinHelper) AddRolesForUserByID(userID uint, roleIDs []uint, domain ...string) error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.enforcer == nil {
		return fmt.Errorf("casbin enforcer not initialized")
	}

	if len(roleIDs) == 0 {
		return nil // 没有角色需要添加
	}

	userSubject := s.PrefixUser(userID)

	// 构建角色主体列表
	roleSubjects := make([]string, len(roleIDs))
	for i, roleID := range roleIDs {
		roleSubjects[i] = s.PrefixRole(roleID)
	}
	var err error
	_, err = s.enforcer.AddRolesForUser(userSubject, roleSubjects, s.HandlerDomain(domain)...)
	if err != nil {
		return fmt.Errorf("failed to add roles for user %d: %v", userID, err)
	}

	return nil
}

// DeleteRolesForUserByID 删除用户ID的多个角色（带前缀）
func (s *CasbinHelper) DeleteRolesForUserByID(userID uint, roleIDs []uint, domain ...string) error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.enforcer == nil {
		return fmt.Errorf("casbin enforcer not initialized")
	}

	userSubject := s.PrefixUser(userID)
	// 如果没有角色ID，根据是否有域（租户）来删除所有角色
	if len(roleIDs) == 0 {
		_, err := s.enforcer.DeleteRolesForUser(userSubject, s.HandlerDomain(domain)...)
		if err != nil {
			return fmt.Errorf("failed to delete roles for user %d: %v", userID, err)
		}
		return nil
	}

	// 批量删除角色 - 使用批量操作提高性能
	domains := s.HandlerDomain(domain)
	for _, roleID := range roleIDs {
		roleSubject := s.PrefixRole(roleID)
		// 带域（租户）的角色删除
		_, err := s.enforcer.DeleteRoleForUser(userSubject, roleSubject, domains...)
		if err != nil {
			return fmt.Errorf("failed to delete role %d for user %d: %v", roleID, userID, err)
		}
	}

	return nil
}

// AddRoleInheritance 添加角色继承关系（子角色继承父角色）
func (s *CasbinHelper) AddRoleInheritance(childRoleID, parentRoleID uint, domain ...string) error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.enforcer == nil {
		return fmt.Errorf("casbin enforcer not initialized")
	}

	childRole := s.PrefixRole(childRoleID)
	parentRole := s.PrefixRole(parentRoleID)

	_, err := s.enforcer.AddRoleForUser(childRole, parentRole, s.HandlerDomain(domain)...)
	if err != nil {
		return fmt.Errorf("failed to add role inheritance from %d to %d: %v", childRoleID, parentRoleID, err)
	}
	return nil
}

// DeleteRoleInheritance 删除角色继承关系
func (s *CasbinHelper) DeleteRoleInheritance(childRoleID, parentRoleID uint, domain ...string) error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.enforcer == nil {
		return fmt.Errorf("casbin enforcer not initialized")
	}
	childRole := s.PrefixRole(childRoleID)
	parentRole := s.PrefixRole(parentRoleID)

	// 如果没有父角色ID，根据是否有域（租户）来删除所有角色
	if parentRoleID == 0 {
		_, err := s.enforcer.DeleteRolesForUser(childRole, s.HandlerDomain(domain)...)
		if err != nil {
			return fmt.Errorf("failed to delete roles for user %d: %v", childRoleID, err)
		}
		return nil
	}
	// 如果有父角色ID，根据是否有域（租户）来删除继承关系
	_, err := s.enforcer.DeleteRoleForUser(childRole, parentRole, s.HandlerDomain(domain)...)
	if err != nil {
		return fmt.Errorf("failed to delete role inheritance from %d to %d: %v", childRoleID, parentRoleID, err)
	}
	return nil
}

// AddPolicyForRole 为角色添加权限策略
func (s *CasbinHelper) AddPolicyForRole(roleID uint, obj, act string, domain ...string) error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.enforcer == nil {
		return fmt.Errorf("casbin enforcer not initialized")
	}
	roleSubject := s.PrefixRole(roleID)
	// 统一使用HandlerDomain处理域参数
	domains := s.HandlerDomain(domain)
	_, err := s.enforcer.AddPolicy(roleSubject, obj, act, domains[0])
	return err
}

// AddPoliciesForRole 为角色批量添加权限策略
func (s *CasbinHelper) AddPoliciesForRole(roleID uint, policies [][]string, domain ...string) error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.enforcer == nil {
		return fmt.Errorf("casbin enforcer not initialized")
	}

	if len(policies) == 0 {
		return nil // 没有策略需要添加
	}

	roleSubject := s.PrefixRole(roleID)

	// 构建完整的策略列表，每个策略的第一个元素是角色主体
	var fullPolicies [][]string
	if len(domain) > 0 {
		// 带域（租户）的策略
		domainStr := domain[0]
		fullPolicies = make([][]string, len(policies))
		for i, policy := range policies {
			// 验证策略格式
			if len(policy) < 2 {
				return fmt.Errorf("invalid policy format: policy must contain at least obj and act, got %v", policy)
			}
			// 创建完整策略：[roleSubject, obj, act, domain...]
			fullPolicy := make([]string, len(policy)+2)
			fullPolicy[0] = roleSubject
			copy(fullPolicy[1:], []string{policy[0], policy[1], domainStr})
			fullPolicies[i] = fullPolicy
		}
	} else {
		// 不带域的策略
		fullPolicies = make([][]string, len(policies))
		for i, policy := range policies {
			// 验证策略格式：每个策略至少包含 obj 和 act
			if len(policy) < 2 {
				return fmt.Errorf("invalid policy format: policy must contain at least obj and act, got %v", policy)
			}
			// 创建完整策略：[roleSubject, obj, act, ...]
			fullPolicy := make([]string, len(policy)+2)
			fullPolicy[0] = roleSubject
			copy(fullPolicy[1:], []string{policy[0], policy[1], "*"})
			fullPolicies[i] = fullPolicy
		}
	}

	// 批量添加策略
	_, err := s.enforcer.AddPolicies(fullPolicies)
	if err != nil {
		return fmt.Errorf("failed to add policies for role %d: %v", roleID, err)
	}

	return nil
}

// RemovePolicyForRole 删除角色的权限策略
func (s *CasbinHelper) RemovePolicyForRole(roleID uint, obj, act string, domain ...string) error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.enforcer == nil {
		return fmt.Errorf("casbin enforcer not initialized")
	}
	roleSubject := s.PrefixRole(roleID)
	// 统一使用HandlerDomain处理域参数
	domains := s.HandlerDomain(domain)
	_, err := s.enforcer.RemovePolicy(roleSubject, obj, act, domains[0])
	return err
}

// RemoveAllPoliciesForRole 删除角色的所有权限策略
func (s *CasbinHelper) RemoveAllPoliciesForRole(roleID uint, domain ...string) error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.enforcer == nil {
		return fmt.Errorf("casbin enforcer not initialized")
	}
	roleSubject := s.PrefixRole(roleID)
	if len(domain) > 0 {
		// 带域（租户）的策略
		_, err := s.enforcer.RemoveFilteredPolicy(0, roleSubject, "", "", domain[0])
		if err != nil {
			return fmt.Errorf("failed to remove all policies for role %d: %v", roleID, err)
		}
		return nil
	}
	// 不带域的策略
	_, err := s.enforcer.RemoveFilteredPolicy(0, roleSubject, "", "", "*")
	if err != nil {
		return fmt.Errorf("failed to remove all policies for role %d: %v", roleID, err)
	}
	return nil
}

// GetRolesForUserByID 获取用户ID的所有角色（去除前缀，返回角色ID）
func (s *CasbinHelper) GetRolesForUserByID(userID uint, domain ...string) ([]uint, error) {
	s.policyMu.RLock()
	defer s.policyMu.RUnlock()
	if s.policyUnavailable != nil {
		return nil, s.policyUnavailable
	}
	if s.enforcer == nil {
		return nil, fmt.Errorf("casbin enforcer not initialized")
	}
	userSubject := s.PrefixUser(userID)
	roles, err := s.enforcer.GetRolesForUser(userSubject, s.HandlerDomain(domain)...)
	if err != nil {
		return nil, err
	}

	// 去除角色前缀并转换为uint
	var roleIDs []uint
	for _, role := range roles {
		if strings.HasPrefix(role, RolePrefix) {
			roleIDStr := role[len(RolePrefix):]
			if roleID, err := strconv.ParseUint(roleIDStr, 10, 32); err == nil {
				roleIDs = append(roleIDs, uint(roleID))
			}
		}
	}
	return roleIDs, nil
}

// GetUsersForRole 获取拥有指定角色的所有用户ID（去除前缀，返回用户ID）
func (s *CasbinHelper) GetUsersForRole(roleID uint, domain ...string) ([]uint, error) {
	s.policyMu.RLock()
	defer s.policyMu.RUnlock()
	if s.policyUnavailable != nil {
		return nil, s.policyUnavailable
	}
	if s.enforcer == nil {
		return nil, fmt.Errorf("casbin enforcer not initialized")
	}
	roleSubject := s.PrefixRole(roleID)
	users, err := s.enforcer.GetUsersForRole(roleSubject, s.HandlerDomain(domain)...)
	if err != nil {
		return nil, err
	}

	// 去除用户前缀并转换为uint
	var userIDs []uint
	for _, user := range users {
		if strings.HasPrefix(user, UserPrefix) {
			userIDStr := user[len(UserPrefix):]
			if userID, err := strconv.ParseUint(userIDStr, 10, 32); err == nil {
				userIDs = append(userIDs, uint(userID))
			}
		}
	}
	return userIDs, nil
}

// HasRoleForUser 检查用户是否拥有指定角色
func (s *CasbinHelper) HasRoleForUser(userID uint, roleID uint, domain ...string) (bool, error) {
	s.policyMu.RLock()
	defer s.policyMu.RUnlock()
	if s.policyUnavailable != nil {
		return false, s.policyUnavailable
	}
	if s.enforcer == nil {
		return false, fmt.Errorf("casbin enforcer not initialized")
	}
	userSubject := s.PrefixUser(userID)
	roleSubject := s.PrefixRole(roleID)
	return s.enforcer.HasRoleForUser(userSubject, roleSubject, s.HandlerDomain(domain)...)
}

// GetPermissionsForUser 获取用户的所有权限
func (s *CasbinHelper) GetPermissionsForUser(userID uint, domain ...string) ([][]string, error) {
	// Casbin lazily populates its field-index map in this query.
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.policyUnavailable != nil {
		return nil, s.policyUnavailable
	}
	if s.enforcer == nil {
		return nil, fmt.Errorf("casbin enforcer not initialized")
	}
	userSubject := s.PrefixUser(userID)
	return s.enforcer.GetPermissionsForUser(userSubject, s.HandlerDomain(domain)...)
}

// ReloadPolicy replaces the local model from persisted policy without writing
// any policy back to the adapter. It is safe alongside helper reads and writes.
func (s *CasbinHelper) ReloadPolicy() error {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	if s.enforcer == nil {
		return fmt.Errorf("casbin enforcer not initialized")
	}
	if err := s.enforcer.LoadPolicy(); err != nil {
		// LoadPolicy retains the old model on failure. It can contain revoked
		// authority, so readers must wait for a successful authoritative reload.
		s.policyUnavailable = fmt.Errorf("casbin policy unavailable: %w", err)
		return err
	}
	s.policyUnavailable = nil
	return nil
}

// startAutoLoadPolicy 从配置读取间隔并启动定期重载策略的goroutine。
func (s *CasbinHelper) startAutoLoadPolicy() {
	autoLoadSeconds := 0
	if app.ConfigYml != nil {
		autoLoadSeconds = app.ConfigYml.GetInt("casbin.autoloadpolicyseconds")
	}
	s.startAutoLoadPolicyWithInterval(time.Duration(autoLoadSeconds) * time.Second)
}

// startAutoLoadPolicyWithInterval is kept separate so lifecycle tests can use
// a short interval without loading the application configuration or database.
func (s *CasbinHelper) startAutoLoadPolicyWithInterval(interval time.Duration) {
	logger := app.Log(context.Background()).Named("casbin")
	if interval <= 0 {
		_ = s.CloseContext(context.Background())
		logger.Info("AutoLoadPolicySeconds not configured or invalid, skip auto reload policy",
			zap.String("event", "casbin.policy_reload.disabled"))
		return
	}

	state := &policyReloadState{
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	s.reloadMu.Lock()
	previous := s.reloadState
	s.reloadState = state
	s.reloadMu.Unlock()

	if previous != nil {
		previous.stopOnce.Do(func() { close(previous.stop) })
		<-previous.done
	}

	go func(reload *policyReloadState) {
		defer close(reload.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		logger.Info("Started auto reload policy goroutine",
			zap.String("event", "casbin.policy_reload.started"),
			zap.Int("interval_seconds", int(interval/time.Second)))

		for {
			select {
			case <-ticker.C:
				select {
				case <-reload.stop:
					logger.Info("Auto reload policy goroutine stopped",
						zap.String("event", "casbin.policy_reload.stopped"))
					return
				default:
				}
				if s.GetEnforcer() == nil {
					continue
				}
				if err := s.ReloadPolicy(); err != nil {
					logger.Warn("Failed to auto reload policy",
						zap.String("event", "casbin.policy_reload.failed"),
						logging.Error(err))
				} else {
					logger.Debug("Auto reload policy successfully",
						zap.String("event", "casbin.policy_reload.succeeded"))
				}
			case <-reload.stop:
				logger.Info("Auto reload policy goroutine stopped",
					zap.String("event", "casbin.policy_reload.stopped"))
				return
			}
		}
	}(state)
}

// CloseContext stops future policy reloads and waits for the current reload and
// its final lifecycle log. Every caller waits on the same state.done channel.
func (s *CasbinHelper) CloseContext(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	s.reloadMu.Lock()
	state := s.reloadState
	if state != nil {
		state.stopOnce.Do(func() { close(state.stop) })
	}
	s.reloadMu.Unlock()
	if state == nil {
		return nil
	}

	// Prefer an already completed stop when both channels are ready. A plain
	// two-way select is deliberately random in that case and can report the
	// caller's deadline after the reload has already finished.
	select {
	case <-state.done:
		s.reloadMu.Lock()
		if s.reloadState == state {
			s.reloadState = nil
		}
		s.reloadMu.Unlock()
		return nil
	default:
	}

	select {
	case <-state.done:
		s.reloadMu.Lock()
		if s.reloadState == state {
			s.reloadState = nil
		}
		s.reloadMu.Unlock()
		return nil
	case <-ctx.Done():
		// Completion may have raced with context cancellation between the
		// first check and this select. Check once more before returning the
		// timeout so a completed stop is never reported as incomplete.
		select {
		case <-state.done:
			s.reloadMu.Lock()
			if s.reloadState == state {
				s.reloadState = nil
			}
			s.reloadMu.Unlock()
			return nil
		default:
		}
		return ctx.Err()
	}
}

// StopAutoLoadPolicy 停止定期重载策略的goroutine并等待其完成。
func (s *CasbinHelper) StopAutoLoadPolicy() {
	_ = s.CloseContext(context.Background())
}
