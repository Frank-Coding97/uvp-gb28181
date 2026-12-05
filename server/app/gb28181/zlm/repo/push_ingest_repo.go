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
	// ErrPushIngestNotFound 表示配置行不存在。
	ErrPushIngestNotFound = errors.New("zlm push ingest not found")
	// ErrPushIngestConflict 表示同节点下 app/stream 已被登记。
	ErrPushIngestConflict = errors.New("zlm push ingest identity conflict")
)

// PushIngestFilter 是列表过滤条件。零值字段表示不过滤。
type PushIngestFilter struct {
	NodeID  int64
	Keyword string
	// AllowedDeptIDs 是当前用户可见的部门集合。
	// ⛔ 与 FullAccess 一起读：FullAccess=false 且集合为空时必须 fail-closed
	// 返回空列表，绝不能退化成「不过滤」。
	AllowedDeptIDs []uint
	// FullAccess 为 true 表示不按部门过滤（data_scope=1 或 notcheckuser）。
	FullAccess bool
}

// PushIngestRepo 持久化推流接入的密钥与备注。
//
// ⛔ 这里不存「是否正在推」：运行态一律实时问 ZLM（getMediaList），
// 落库会在节点重启后变成永久假数据。
type PushIngestRepo struct {
	db  *gorm.DB
	now func() time.Time
}

func NewPushIngestRepo(db *gorm.DB) *PushIngestRepo {
	return &PushIngestRepo{db: db, now: time.Now}
}

func (r *PushIngestRepo) currentTime() time.Time { return r.now().UTC() }

func (r *PushIngestRepo) Create(ctx context.Context, row *gbmodels.GbZLMPushIngest) error {
	if row == nil {
		return ErrManagedResourceInvalidInput
	}
	now := r.currentTime()
	row.CreatedAt = now
	row.UpdatedAt = now
	if err := r.db.WithContext(ctx).Create(row).Error; err != nil {
		if isDuplicateKey(err) {
			return ErrPushIngestConflict
		}
		return err
	}
	return nil
}

func (r *PushIngestRepo) GetByID(ctx context.Context, id uint64) (*gbmodels.GbZLMPushIngest, error) {
	var row gbmodels.GbZLMPushIngest
	result := r.db.WithContext(ctx).Where("id = ?", id).Limit(1).Find(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrPushIngestNotFound
	}
	return &row, nil
}

// GetByIdentity 按节点 + app + stream 查配置行，供 on_publish 校验使用。
func (r *PushIngestRepo) GetByIdentity(ctx context.Context, nodeID int64, app, stream string) (*gbmodels.GbZLMPushIngest, error) {
	var row gbmodels.GbZLMPushIngest
	result := r.db.WithContext(ctx).
		Where("node_id = ? AND app = ? AND stream = ?", nodeID, app, stream).
		Limit(1).Find(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrPushIngestNotFound
	}
	return &row, nil
}

// List 返回符合条件的全部配置行（按创建时间倒序）。
//
// 与拉流代理同一口径：人工登记的资源量级在百级，跨节点汇总要合并节点地址与端口，
// 所以这里不分页，调用方拿到全量后在内存里分页。
func (r *PushIngestRepo) List(ctx context.Context, filter PushIngestFilter) ([]gbmodels.GbZLMPushIngest, error) {
	query := r.db.WithContext(ctx).Model(&gbmodels.GbZLMPushIngest{})
	if filter.NodeID > 0 {
		query = query.Where("node_id = ?", filter.NodeID)
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("name LIKE ? OR app LIKE ? OR stream LIKE ?", like, like, like)
	}
	if !filter.FullAccess {
		if len(filter.AllowedDeptIDs) == 0 {
			query = query.Where("1 = 0")
		} else {
			query = query.Where("owner_dept_id IN ?", filter.AllowedDeptIDs)
		}
	}
	var rows []gbmodels.GbZLMPushIngest
	if err := query.Order("created_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// PushIngestMeta 是「可以改、但不是身份」的字段集合。
// 节点/app/stream 是身份，密钥有单独的重置入口，都不在这里。
type PushIngestMeta struct {
	Name          string
	Enabled       bool
	EnableAudio   bool
	RecordEnabled bool
}

// UpdateMeta 更新备注、启用状态与两个媒体开关。
func (r *PushIngestRepo) UpdateMeta(ctx context.Context, id uint64, meta PushIngestMeta) (*gbmodels.GbZLMPushIngest, error) {
	result := r.db.WithContext(ctx).Model(&gbmodels.GbZLMPushIngest{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"name": meta.Name, "enabled": meta.Enabled,
			"enable_audio": meta.EnableAudio, "record_enabled": meta.RecordEnabled,
			"updated_at": r.currentTime(),
		})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrPushIngestNotFound
	}
	return r.GetByID(ctx, id)
}

func (r *PushIngestRepo) UpdateSecret(ctx context.Context, id uint64, secret string) (*gbmodels.GbZLMPushIngest, error) {
	result := r.db.WithContext(ctx).Model(&gbmodels.GbZLMPushIngest{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{"secret": secret, "updated_at": r.currentTime()})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrPushIngestNotFound
	}
	return r.GetByID(ctx, id)
}

func (r *PushIngestRepo) Delete(ctx context.Context, id uint64) error {
	result := r.db.WithContext(ctx).Where("id = ?", id).Delete(&gbmodels.GbZLMPushIngest{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrPushIngestNotFound
	}
	return nil
}
