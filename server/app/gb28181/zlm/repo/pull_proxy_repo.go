package repo

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

var (
	// ErrPullProxyNotFound 表示配置行不存在。
	ErrPullProxyNotFound = errors.New("zlm pull proxy not found")
	// ErrPullProxyConflict 表示同节点下 app/stream 已被占用。
	ErrPullProxyConflict = errors.New("zlm pull proxy identity conflict")
)

// PullProxyFilter 是跨节点列表的过滤条件。零值字段表示不过滤。
type PullProxyFilter struct {
	NodeID int64
	// Enabled 为 nil 表示不按启用状态过滤。
	Enabled *bool
	// Keyword 模糊匹配名称、流 ID 与源地址。
	Keyword string
	// AllowedDeptIDs 是当前用户可见的部门集合。
	// ⛔ 与 FullAccess 一起读：FullAccess=false 且集合为空时必须 fail-closed
	// 返回空列表，绝不能退化成「不过滤」——那等于把全部部门的配置暴露出去。
	AllowedDeptIDs []uint
	// FullAccess 为 true 表示不按部门过滤（data_scope=1 或 notcheckuser）。
	FullAccess bool
}

// PullProxyRepo 持久化拉流代理的创建参数。
//
// ⛔ 这里只存配置，不存在线状态：ZLM 重启或回收流之后，
// 库里的「在线」会变成永久假数据。
type PullProxyRepo struct {
	db  *gorm.DB
	now func() time.Time
}

func NewPullProxyRepo(db *gorm.DB) *PullProxyRepo {
	return &PullProxyRepo{db: db, now: time.Now}
}

func (r *PullProxyRepo) currentTime() time.Time { return r.now().UTC() }

func (r *PullProxyRepo) Create(ctx context.Context, row *gbmodels.GbZLMPullProxy) error {
	if row == nil {
		return ErrManagedResourceInvalidInput
	}
	now := r.currentTime()
	row.CreatedAt = now
	row.UpdatedAt = now
	// ⛔ 这里必须用普通 Create：模型上刻意没有 gorm 的 `default:` 标签，
	// 零值（如 enabled=false）才能如实写库。若将来给模型补 default 标签，
	// GORM 会跳过零值并让数据库默认值生效，表现为「建了停用却变成启用」。
	if err := r.db.WithContext(ctx).Create(row).Error; err != nil {
		if isDuplicateKey(err) {
			return ErrPullProxyConflict
		}
		return err
	}
	return nil
}

func (r *PullProxyRepo) GetByID(ctx context.Context, id uint64) (*gbmodels.GbZLMPullProxy, error) {
	var row gbmodels.GbZLMPullProxy
	result := r.db.WithContext(ctx).Where("id = ?", id).Limit(1).Find(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrPullProxyNotFound
	}
	return &row, nil
}

// GetByIdentity 按节点 + app + stream 查配置行，供 on_stream_not_found 按需重建使用。
func (r *PullProxyRepo) GetByIdentity(ctx context.Context, nodeID int64, app, stream string) (*gbmodels.GbZLMPullProxy, error) {
	var row gbmodels.GbZLMPullProxy
	result := r.db.WithContext(ctx).
		Where("node_id = ? AND app = ? AND stream = ?", nodeID, app, stream).
		Limit(1).Find(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrPullProxyNotFound
	}
	return &row, nil
}

// List 返回符合条件的全部配置行（按创建时间倒序）。
//
// 跨节点汇总无法在 SQL 里完成「配置 + 各节点运行态」的联合筛选，
// 因此这里不分页：调用方拿到全量配置行，合并运行态后再在内存里分页。
// 拉流代理是人工创建的有限资源，量级在百级，全量取出是安全的。
func (r *PullProxyRepo) List(ctx context.Context, filter PullProxyFilter) ([]gbmodels.GbZLMPullProxy, error) {
	query := r.db.WithContext(ctx).Model(&gbmodels.GbZLMPullProxy{})
	if filter.NodeID > 0 {
		query = query.Where("node_id = ?", filter.NodeID)
	}
	if filter.Enabled != nil {
		query = query.Where("enabled = ?", *filter.Enabled)
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("name LIKE ? OR stream LIKE ? OR source_url LIKE ?", like, like, like)
	}
	if !filter.FullAccess {
		if len(filter.AllowedDeptIDs) == 0 {
			query = query.Where("1 = 0")
		} else {
			query = query.Where("owner_dept_id IN ?", filter.AllowedDeptIDs)
		}
	}
	var rows []gbmodels.GbZLMPullProxy
	if err := query.Order("created_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// UpdateConfig 更新可编辑的配置项。
//
// ⛔ 节点与源地址不可改：流 ID 是源地址的指纹，改地址等于换一路流，
// 只能删除后重建，否则「表里的 stream」与「ZLM 上真正拉的地址」会脱节。
// 名称不在重建判据里（改名字不影响 ZLM 侧代理对象），所以这里一并更新。
func (r *PullProxyRepo) UpdateConfig(ctx context.Context, id uint64, patch gbmodels.GbZLMPullProxy) (*gbmodels.GbZLMPullProxy, error) {
	updates := map[string]interface{}{
		"name":         patch.Name,
		"timeout_sec":  patch.TimeoutSec,
		"rtp_type":     patch.RTPType,
		"none_reader":  patch.NoneReader,
		"retry_count":  patch.RetryCount,
		"enable_audio": patch.EnableAudio,
		"enable_mp4":   patch.EnableMP4,
		"updated_at":   r.currentTime(),
	}
	result := r.db.WithContext(ctx).Model(&gbmodels.GbZLMPullProxy{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		if isDuplicateKey(result.Error) {
			return nil, ErrPullProxyConflict
		}
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrPullProxyNotFound
	}
	return r.GetByID(ctx, id)
}

func (r *PullProxyRepo) SetEnabled(ctx context.Context, id uint64, enabled bool) error {
	result := r.db.WithContext(ctx).Model(&gbmodels.GbZLMPullProxy{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{"enabled": enabled, "updated_at": r.currentTime()})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrPullProxyNotFound
	}
	return nil
}

func (r *PullProxyRepo) Delete(ctx context.Context, id uint64) error {
	result := r.db.WithContext(ctx).Where("id = ?", id).Delete(&gbmodels.GbZLMPullProxy{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrPullProxyNotFound
	}
	return nil
}

// isDuplicateKey 兼容 MySQL 1062 / PostgreSQL 23505 / SQLite 2067。
func isDuplicateKey(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "duplicate entry") ||
		strings.Contains(text, "duplicate key") ||
		strings.Contains(text, "unique constraint")
}
