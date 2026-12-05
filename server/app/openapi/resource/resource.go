// Package resource contains the machine-client resource boundary. It does not
// use the backend user's visibility or shared-device permissions.
package resource

import (
	"context"
	"errors"
	"sort"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

var (
	ErrResourceNotFound       = errors.New("resource not found")
	ErrInvalidListOptions     = errors.New("invalid resource list options")
	ErrInvalidDepartmentScope = errors.New("invalid department data scope")
	ErrResourceUnavailable    = errors.New("resource database unavailable")
)

// The values intentionally match the role data-scope contract used by the
// administration UI: 3 is the current department and 4 includes all active
// descendants. OpenAPI clients do not support the role-level "all" or
// "custom" modes.
const (
	DataScopeDepartment            int8 = 3
	DataScopeDepartmentAndChildren int8 = 4
)

// DepartmentScope is the immutable department boundary attached to an
// authenticated OpenAPI client. OwnerDeptID is trusted from the client row,
// never from an HTTP request.
type DepartmentScope struct {
	OwnerDeptID uint
	DataScope   int8
}

func (scope DepartmentScope) validate() error {
	if scope.OwnerDeptID == 0 {
		return ErrResourceNotFound
	}
	if scope.DataScope != DataScopeDepartment && scope.DataScope != DataScopeDepartmentAndChildren {
		return ErrInvalidDepartmentScope
	}
	return nil
}

// Service performs resource queries using a trusted, exact owner department.
// ownerDeptID is supplied by the OpenAPI authentication chain; it is never
// read from a request query or body.
type Service struct {
	db *gorm.DB
}

func New(db *gorm.DB) *Service { return &Service{db: db} }

type Device struct {
	DeviceID               string     `json:"deviceId"`
	Name                   string     `json:"name"`
	Alias                  string     `json:"alias"`
	Manufacturer           string     `json:"manufacturer"`
	Model                  string     `json:"model"`
	Status                 string     `json:"status"`
	Firmware               string     `json:"firmware"`
	Transport              string     `json:"transport"`
	IP                     string     `json:"ip"`
	Port                   int        `json:"port"`
	RegisterTime           *time.Time `json:"registerTime"`
	RegisterExpireAt       *time.Time `json:"registerExpireAt"`
	KeepaliveTime          *time.Time `json:"keepaliveTime"`
	KeepaliveInterval      int        `json:"keepaliveInterval"`
	Expires                int        `json:"expires"`
	OfflineAt              *time.Time `json:"offlineAt"`
	ChannelCount           int64      `json:"channelCount"`
	OnlineChannelCount     int64      `json:"onlineChannelCount"`
	ReportedVersion        string     `json:"reportedVersion"`
	EffectiveVersion       string     `json:"effectiveVersion"`
	EffectiveVersionSource string     `json:"effectiveVersionSource"`
	EffectiveVersionAt     *time.Time `json:"effectiveVersionAt"`
	ProtocolOverride       string     `json:"protocolOverride"`
	SubscribeCapability    string     `json:"subscribeCapability"`
	SubscribeLastTest      *time.Time `json:"subscribeLastTest"`
	SubscribeExpiresAt     *time.Time `json:"subscribeExpiresAt"`
	ReportedCharset        string     `json:"reportedCharset"`
	WireCharset            string     `json:"wireCharset"`
	ReportedCharsetAt      *time.Time `json:"reportedCharsetAt"`
	CreatedAt              *time.Time `json:"createdAt"`
	UpdatedAt              *time.Time `json:"updatedAt"`
}

type Channel struct {
	DeviceID                 string     `json:"deviceId"`
	ChannelID                string     `json:"channelId"`
	Name                     string     `json:"name"`
	Alias                    string     `json:"alias"`
	Manufacturer             string     `json:"manufacturer"`
	Model                    string     `json:"model"`
	Status                   string     `json:"status"`
	PTZType                  int8       `json:"ptzType"`
	Owner                    string     `json:"owner"`
	CivilCode                string     `json:"civilCode"`
	ParentID                 string     `json:"parentId"`
	RoomType                 int8       `json:"roomType"`
	SupplyLightType          int8       `json:"supplyLightType"`
	DirectionType            int8       `json:"directionType"`
	Resolution               string     `json:"resolution"`
	PositionType             int8       `json:"positionType"`
	UseType                  int8       `json:"useType"`
	PhotoelectricImagingType string     `json:"photoelectricImagingType"`
	CapturePositionType      string     `json:"capturePositionType"`
	StreamNumberList         string     `json:"streamNumberList"`
	IPAddress                string     `json:"ipAddress"`
	Port                     int        `json:"port"`
	Longitude                float64    `json:"longitude"`
	Latitude                 float64    `json:"latitude"`
	PositionSource           string     `json:"positionSource"`
	PositionUpdatedAt        *time.Time `json:"positionUpdatedAt"`
	StatusEvent              string     `json:"statusEvent"`
	StreamID                 string     `json:"streamId"`
	OnDemandLive             bool       `json:"onDemandLive"`
	StreamTransport          string     `json:"streamTransport"`
	AudioEnabled             bool       `json:"audioEnabled"`
	RecordingMode            string     `json:"recordingMode"`
	CloudRecordingEnabled    bool       `json:"cloudRecordingEnabled"`
	CloudRecordingState      string     `json:"cloudRecordingState"`
	CloudRecordingError      string     `json:"cloudRecordingError"`
	CloudRecordingUpdatedAt  *time.Time `json:"cloudRecordingUpdatedAt"`
	SnapshotAt               *time.Time `json:"snapshotAt"`
	CreatedAt                *time.Time `json:"createdAt"`
	UpdatedAt                *time.Time `json:"updatedAt"`
}

type DeviceStatus struct {
	DeviceID          string     `json:"deviceId"`
	Status            string     `json:"status"`
	Online            *bool      `json:"online"`
	RegisterTime      *time.Time `json:"registerTime"`
	RegisterExpireAt  *time.Time `json:"registerExpireAt"`
	KeepaliveTime     *time.Time `json:"keepaliveTime"`
	KeepaliveInterval int        `json:"keepaliveInterval"`
	Expires           int        `json:"expires"`
	OfflineAt         *time.Time `json:"offlineAt"`
	ProtocolVersion   string     `json:"protocolVersion"`
}

type ChannelStatus struct {
	DeviceID                string     `json:"deviceId"`
	ChannelID               string     `json:"channelId"`
	Status                  string     `json:"status"`
	Online                  *bool      `json:"online"`
	StatusEvent             string     `json:"statusEvent"`
	StreamID                string     `json:"streamId"`
	OnDemandLive            bool       `json:"onDemandLive"`
	StreamTransport         string     `json:"streamTransport"`
	AudioEnabled            bool       `json:"audioEnabled"`
	RecordingMode           string     `json:"recordingMode"`
	CloudRecordingEnabled   bool       `json:"cloudRecordingEnabled"`
	CloudRecordingState     string     `json:"cloudRecordingState"`
	CloudRecordingError     string     `json:"cloudRecordingError"`
	CloudRecordingUpdatedAt *time.Time `json:"cloudRecordingUpdatedAt"`
	SnapshotAt              *time.Time `json:"snapshotAt"`
}

type StorageCard struct {
	CardID         int       `json:"cardId"`
	HddName        string    `json:"hddName"`
	Status         string    `json:"status"`
	FormatProgress *int      `json:"formatProgress,omitempty"`
	CapacityMB     int       `json:"capacityMb"`
	FreeSpaceMB    int       `json:"freeSpaceMb"`
	ObservedAt     time.Time `json:"observedAt"`
}

type StorageCardSnapshot struct {
	Items      []StorageCard `json:"items"`
	Freshness  string        `json:"freshness"`
	ObservedAt *time.Time    `json:"observedAt,omitempty"`
}

type DevicePage struct {
	Items    []Device `json:"items"`
	Page     int      `json:"page"`
	PageSize int      `json:"pageSize"`
	Total    int64    `json:"total"`
}

type ChannelPage struct {
	Items    []Channel `json:"items"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
	Total    int64     `json:"total"`
}

type DeviceListOptions struct {
	Manufacturer, Model, Transport, ProtocolVersion, Sort, Order string
	Page                                                         int
	PageSize                                                     int
	Keyword                                                      string
	Status                                                       string
}

type ChannelListOptions struct {
	Manufacturer, Model, StreamTransport, Sort, Order string
	PTZType                                           *int8
	AudioEnabled                                      *bool
	Page                                              int
	PageSize                                          int
	Keyword                                           string
	Status                                            string
}

type deviceRow struct {
	DeviceID               string
	Name                   string
	Alias                  string
	Manufacturer           string
	Model                  string
	Status                 *int8
	Firmware               string
	Transport              string
	IP                     string
	Port                   int
	RegisterTime           *time.Time
	RegisterExpireAt       *time.Time
	KeepaliveTime          *time.Time
	KeepaliveInterval      int
	Expires                int
	OfflineAt              *time.Time
	ChannelCount           int64
	OnlineChannelCount     int64
	ReportedVersion        string
	EffectiveVersion       string
	EffectiveVersionSource string
	EffectiveVersionAt     *time.Time
	ProtocolOverride       string
	SubscribeCapability    string
	SubscribeLastTest      *time.Time
	SubscribeExpiresAt     *time.Time
	ReportedCharset        string
	WireCharset            string
	ReportedCharsetAt      *time.Time
	CreatedAt              *time.Time
	UpdatedAt              *time.Time
}

type channelRow struct {
	DeviceID                 string
	ChannelID                string
	Name                     string
	Alias                    string
	Manufacturer             string
	Model                    string
	Status                   *int8
	PTZType                  int8
	Owner                    string
	CivilCode                string
	ParentID                 string
	RoomType                 int8
	SupplyLightType          int8
	DirectionType            int8
	Resolution               string
	PositionType             int8
	UseType                  int8
	PhotoelectricImagingType string
	CapturePositionType      string
	StreamNumberList         string
	IPAddress                string
	Port                     int
	Longitude                float64
	Latitude                 float64
	PositionSource           string
	PositionUpdatedAt        *time.Time
	StatusEvent              string
	StreamID                 string
	OnDemandLive             bool
	StreamTransport          string
	AudioEnabled             bool
	RecordingMode            string
	CloudRecordingEnabled    bool
	CloudRecordingState      string
	CloudRecordingError      string
	CloudRecordingUpdatedAt  *time.Time
	SnapshotAt               *time.Time
	CreatedAt                *time.Time
	UpdatedAt                *time.Time
}

func (s *Service) ListDevices(ctx context.Context, ownerDeptID uint, options DeviceListOptions) (DevicePage, error) {
	return s.ListDevicesInScope(ctx, DepartmentScope{OwnerDeptID: ownerDeptID, DataScope: DataScopeDepartment}, options)
}

func (s *Service) ListDevicesInScope(ctx context.Context, scope DepartmentScope, options DeviceListOptions) (DevicePage, error) {
	options, err := normalizeDeviceOptions(options)
	if err != nil {
		return DevicePage{}, err
	}
	departmentIDs, err := ResolveDepartmentIDs(ctx, s.db, scope)
	if err != nil {
		return DevicePage{}, err
	}
	query, err := s.deviceQuery(ctx, departmentIDs, options)
	if err != nil {
		return DevicePage{}, err
	}
	var total int64
	if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return DevicePage{}, err
	}
	query = s.withDeviceCounts(ctx, query, departmentIDs)
	rows := make([]deviceRow, 0)
	if err := query.Select(deviceSelectColumns).
		Order(resourceOrder(options.Sort, options.Order, deviceSortColumns, "d.device_id")).
		Offset((options.Page - 1) * options.PageSize).
		Limit(options.PageSize).
		Find(&rows).Error; err != nil {
		return DevicePage{}, err
	}
	items := make([]Device, 0, len(rows))
	for _, row := range rows {
		items = append(items, deviceFromRow(row))
	}
	return DevicePage{Items: items, Page: options.Page, PageSize: options.PageSize, Total: total}, nil
}

func (s *Service) GetDevice(ctx context.Context, ownerDeptID uint, deviceID string) (Device, error) {
	return s.GetDeviceInScope(ctx, DepartmentScope{OwnerDeptID: ownerDeptID, DataScope: DataScopeDepartment}, deviceID)
}

func (s *Service) GetDeviceInScope(ctx context.Context, scope DepartmentScope, deviceID string) (Device, error) {
	if !validGBCode(deviceID) {
		return Device{}, ErrResourceNotFound
	}
	departmentIDs, err := ResolveDepartmentIDs(ctx, s.db, scope)
	if err != nil {
		return Device{}, err
	}
	query, err := s.deviceQuery(ctx, departmentIDs, DeviceListOptions{})
	if err != nil {
		return Device{}, err
	}
	query = s.withDeviceCounts(ctx, query, departmentIDs)
	rows := make([]deviceRow, 0, 1)
	if err := query.Where("d.device_id = ?", deviceID).
		Select(deviceSelectColumns).
		Find(&rows).Error; err != nil {
		return Device{}, err
	}
	if len(rows) != 1 {
		return Device{}, ErrResourceNotFound
	}
	return deviceFromRow(rows[0]), nil
}

func (s *Service) GetDeviceStatus(ctx context.Context, ownerDeptID uint, deviceID string) (DeviceStatus, error) {
	return s.GetDeviceStatusInScope(ctx, DepartmentScope{OwnerDeptID: ownerDeptID, DataScope: DataScopeDepartment}, deviceID)
}

func (s *Service) GetDeviceStatusInScope(ctx context.Context, scope DepartmentScope, deviceID string) (DeviceStatus, error) {
	device, err := s.GetDeviceInScope(ctx, scope, deviceID)
	if err != nil {
		return DeviceStatus{}, err
	}
	return DeviceStatus{DeviceID: device.DeviceID, Status: device.Status, Online: resourceOnline(device.Status), RegisterTime: device.RegisterTime, RegisterExpireAt: device.RegisterExpireAt, KeepaliveTime: device.KeepaliveTime, KeepaliveInterval: device.KeepaliveInterval, Expires: device.Expires, OfflineAt: device.OfflineAt, ProtocolVersion: device.EffectiveVersion}, nil
}

func (s *Service) ListChannels(ctx context.Context, ownerDeptID uint, deviceID string, options ChannelListOptions) (ChannelPage, error) {
	return s.ListChannelsInScope(ctx, DepartmentScope{OwnerDeptID: ownerDeptID, DataScope: DataScopeDepartment}, deviceID, options)
}

func (s *Service) ListChannelsInScope(ctx context.Context, scope DepartmentScope, deviceID string, options ChannelListOptions) (ChannelPage, error) {
	options, err := normalizeChannelOptions(options)
	if err != nil {
		return ChannelPage{}, err
	}
	if !validGBCode(deviceID) {
		return ChannelPage{}, ErrResourceNotFound
	}
	if _, err := s.GetDeviceInScope(ctx, scope, deviceID); err != nil {
		return ChannelPage{}, err
	}
	departmentIDs, err := ResolveDepartmentIDs(ctx, s.db, scope)
	if err != nil {
		return ChannelPage{}, err
	}
	query, err := s.channelQuery(ctx, departmentIDs, deviceID, options)
	if err != nil {
		return ChannelPage{}, err
	}
	var total int64
	if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return ChannelPage{}, err
	}
	rows := make([]channelRow, 0)
	if err := query.Select(channelSelectColumns).
		Order(resourceOrder(options.Sort, options.Order, channelSortColumns, "c.channel_id")).
		Offset((options.Page - 1) * options.PageSize).
		Limit(options.PageSize).
		Find(&rows).Error; err != nil {
		return ChannelPage{}, err
	}
	items := make([]Channel, 0, len(rows))
	for _, row := range rows {
		items = append(items, channelFromRow(row))
	}
	return ChannelPage{Items: items, Page: options.Page, PageSize: options.PageSize, Total: total}, nil
}

func (s *Service) GetChannel(ctx context.Context, ownerDeptID uint, deviceID, channelID string) (Channel, error) {
	return s.GetChannelInScope(ctx, DepartmentScope{OwnerDeptID: ownerDeptID, DataScope: DataScopeDepartment}, deviceID, channelID)
}

func (s *Service) GetChannelInScope(ctx context.Context, scope DepartmentScope, deviceID, channelID string) (Channel, error) {
	if !validGBCode(deviceID) || !validGBCode(channelID) {
		return Channel{}, ErrResourceNotFound
	}
	departmentIDs, err := ResolveDepartmentIDs(ctx, s.db, scope)
	if err != nil {
		return Channel{}, err
	}
	query, err := s.channelQuery(ctx, departmentIDs, deviceID, ChannelListOptions{})
	if err != nil {
		return Channel{}, err
	}
	rows := make([]channelRow, 0, 1)
	if err := query.Where("c.channel_id = ?", channelID).
		Select(channelSelectColumns).
		Find(&rows).Error; err != nil {
		return Channel{}, err
	}
	if len(rows) != 1 {
		return Channel{}, ErrResourceNotFound
	}
	return channelFromRow(rows[0]), nil
}

func (s *Service) GetChannelStatus(ctx context.Context, ownerDeptID uint, deviceID, channelID string) (ChannelStatus, error) {
	return s.GetChannelStatusInScope(ctx, DepartmentScope{OwnerDeptID: ownerDeptID, DataScope: DataScopeDepartment}, deviceID, channelID)
}

func (s *Service) GetChannelStatusInScope(ctx context.Context, scope DepartmentScope, deviceID, channelID string) (ChannelStatus, error) {
	channel, err := s.GetChannelInScope(ctx, scope, deviceID, channelID)
	if err != nil {
		return ChannelStatus{}, err
	}
	return ChannelStatus{DeviceID: channel.DeviceID, ChannelID: channel.ChannelID, Status: channel.Status, Online: resourceOnline(channel.Status), StatusEvent: channel.StatusEvent, StreamID: channel.StreamID, OnDemandLive: channel.OnDemandLive, StreamTransport: channel.StreamTransport, AudioEnabled: channel.AudioEnabled, RecordingMode: channel.RecordingMode, CloudRecordingEnabled: channel.CloudRecordingEnabled, CloudRecordingState: channel.CloudRecordingState, CloudRecordingError: channel.CloudRecordingError, CloudRecordingUpdatedAt: channel.CloudRecordingUpdatedAt, SnapshotAt: channel.SnapshotAt}, nil
}

func (s *Service) GetChannelControlCapabilitiesInScope(ctx context.Context, scope DepartmentScope, deviceID, channelID string) (manscdp.ControlCapabilities, error) {
	if !validGBCode(deviceID) || !validGBCode(channelID) {
		return manscdp.ControlCapabilities{}, ErrResourceNotFound
	}
	departmentIDs, err := ResolveDepartmentIDs(ctx, s.db, scope)
	if err != nil {
		return manscdp.ControlCapabilities{}, err
	}
	query, err := s.channelQuery(ctx, departmentIDs, deviceID, ChannelListOptions{})
	if err != nil {
		return manscdp.ControlCapabilities{}, err
	}
	var rows []struct {
		Capabilities *string
		PTZType      int8
	}
	if err := query.Where("c.channel_id = ?", channelID).Select("c.capabilities, c.ptz_type").Limit(2).Find(&rows).Error; err != nil {
		return manscdp.ControlCapabilities{}, err
	}
	if len(rows) != 1 {
		return manscdp.ControlCapabilities{}, ErrResourceNotFound
	}
	return manscdp.ParseControlCapabilities(rows[0].Capabilities, rows[0].PTZType), nil
}

func (s *Service) GetChannelStorageCardsInScope(ctx context.Context, scope DepartmentScope, deviceID, channelID string) (StorageCardSnapshot, error) {
	channel, err := s.GetChannelInScope(ctx, scope, deviceID, channelID)
	if err != nil {
		return StorageCardSnapshot{}, err
	}
	departmentIDs, err := ResolveDepartmentIDs(ctx, s.db, scope)
	if err != nil {
		return StorageCardSnapshot{}, err
	}
	var device struct{ ID uint }
	result := s.db.WithContext(ctx).Table("gb_device").Select("id").
		Where("device_id = ? AND owner_dept_id IN ? AND deleted_at IS NULL", deviceID, departmentIDs).
		Limit(2).Find(&device)
	if result.Error != nil {
		return StorageCardSnapshot{}, result.Error
	}
	if result.RowsAffected != 1 {
		return StorageCardSnapshot{}, ErrResourceNotFound
	}
	var rows []gbmodels.GbDeviceStorageCard
	if err := s.db.WithContext(ctx).Where("device_id = ? AND target_code = ?", device.ID, channel.ChannelID).
		Order("card_id ASC").Find(&rows).Error; err != nil {
		return StorageCardSnapshot{}, err
	}
	snapshot := StorageCardSnapshot{Items: make([]StorageCard, 0, len(rows)), Freshness: string(gbmodels.PTZFreshnessUnknown)}
	var latest time.Time
	for _, row := range rows {
		snapshot.Items = append(snapshot.Items, StorageCard{
			CardID: row.CardID, HddName: row.HddName, Status: string(row.Status), FormatProgress: row.FormatProgress,
			CapacityMB: row.CapacityMB, FreeSpaceMB: row.FreeSpaceMB, ObservedAt: row.ObservedAt,
		})
		if row.ObservedAt.After(latest) {
			latest = row.ObservedAt
		}
	}
	if !latest.IsZero() {
		snapshot.ObservedAt = &latest
		freshness := gbmodels.PTZFreshnessFresh
		if time.Since(latest) > time.Minute {
			freshness = gbmodels.PTZFreshnessStale
		}
		snapshot.Freshness = string(freshness)
	}
	return snapshot, nil
}

func ResolveDepartmentIDs(ctx context.Context, db *gorm.DB, scope DepartmentScope) ([]uint, error) {
	if err := scope.validate(); err != nil {
		return nil, err
	}
	if db == nil {
		return nil, ErrResourceUnavailable
	}
	var departments []struct {
		ID       uint
		ParentID *uint
		Status   *int8
	}
	if err := db.WithContext(ctx).Table("sys_department").Select("id, parent_id, status").Where("deleted_at IS NULL").Find(&departments).Error; err != nil {
		return nil, err
	}
	children := make(map[uint][]uint, len(departments))
	active := make(map[uint]bool, len(departments))
	for _, department := range departments {
		active[department.ID] = department.Status != nil && *department.Status == 1
		if department.ParentID != nil && *department.ParentID != 0 {
			children[*department.ParentID] = append(children[*department.ParentID], department.ID)
		}
	}
	if !active[scope.OwnerDeptID] {
		return nil, ErrResourceNotFound
	}
	ids := []uint{scope.OwnerDeptID}
	seen := map[uint]struct{}{scope.OwnerDeptID: {}}
	if scope.DataScope == DataScopeDepartmentAndChildren {
		for index := 0; index < len(ids); index++ {
			for _, childID := range children[ids[index]] {
				if !active[childID] {
					continue
				}
				if _, ok := seen[childID]; ok {
					continue
				}
				seen[childID] = struct{}{}
				ids = append(ids, childID)
			}
		}
	}
	sort.Slice(ids[1:], func(i, j int) bool { return ids[1+i] < ids[1+j] })
	return ids, nil
}

func (s *Service) deviceQuery(ctx context.Context, departmentIDs []uint, options DeviceListOptions) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrResourceUnavailable
	}
	if len(departmentIDs) == 0 {
		return nil, ErrResourceNotFound
	}
	query := s.db.WithContext(ctx).Table("gb_device AS d").
		Joins("JOIN sys_department AS dept ON dept.id = d.owner_dept_id AND dept.status = ? AND dept.deleted_at IS NULL", 1).
		Where("d.owner_dept_id IN ? AND d.owner_dept_id <> 0 AND d.deleted_at IS NULL", departmentIDs).
		Where("NOT EXISTS (SELECT 1 FROM gb_device AS d2 WHERE d2.device_id = d.device_id AND d2.deleted_at IS NULL AND d2.id <> d.id)")
	if options.Keyword != "" {
		keyword := "%" + options.Keyword + "%"
		query = query.Where("(d.device_id LIKE ? OR d.name LIKE ? OR d.alias LIKE ? OR d.manufacturer LIKE ? OR d.model LIKE ?)", keyword, keyword, keyword, keyword, keyword)
	}
	for column, value := range map[string]string{"d.manufacturer": options.Manufacturer, "d.model": options.Model, "d.transport": options.Transport, "d.effective_version": options.ProtocolVersion} {
		if value != "" {
			query = query.Where(column+" = ?", value)
		}
	}
	return applyStatusFilter(query, "d.status", options.Status), nil
}

func (s *Service) channelQuery(ctx context.Context, departmentIDs []uint, deviceID string, options ChannelListOptions) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrResourceUnavailable
	}
	if len(departmentIDs) == 0 {
		return nil, ErrResourceNotFound
	}
	query := s.db.WithContext(ctx).Table("gb_channel AS c").Where("c.catalog_present = ?", true).
		Joins("JOIN gb_device AS d ON d.device_id = c.device_id AND d.deleted_at IS NULL").
		Joins("JOIN sys_department AS dept ON dept.id = d.owner_dept_id AND dept.status = ? AND dept.deleted_at IS NULL", 1).
		Where("d.device_id = ? AND d.owner_dept_id IN ? AND d.owner_dept_id <> 0", deviceID, departmentIDs).
		Where("c.owner_dept_id = d.owner_dept_id AND c.deleted_at IS NULL").
		Where("NOT EXISTS (SELECT 1 FROM gb_device AS d2 WHERE d2.device_id = d.device_id AND d2.deleted_at IS NULL AND d2.id <> d.id)").
		Where("NOT EXISTS (SELECT 1 FROM gb_channel AS c2 WHERE c2.device_id = c.device_id AND c2.channel_id = c.channel_id AND c2.deleted_at IS NULL AND c2.id <> c.id)")
	if options.Keyword != "" {
		keyword := "%" + options.Keyword + "%"
		query = query.Where("(c.channel_id LIKE ? OR c.name LIKE ? OR c.alias LIKE ? OR c.manufacturer LIKE ? OR c.model LIKE ?)", keyword, keyword, keyword, keyword, keyword)
	}
	for column, value := range map[string]string{"c.manufacturer": options.Manufacturer, "c.model": options.Model, "c.stream_transport": options.StreamTransport} {
		if value != "" {
			query = query.Where(column+" = ?", value)
		}
	}
	if options.PTZType != nil {
		query = query.Where("c.ptz_type = ?", *options.PTZType)
	}
	if options.AudioEnabled != nil {
		query = query.Where("c.audio_enabled = ?", *options.AudioEnabled)
	}
	return applyStatusFilter(query, "c.status", options.Status), nil
}

func applyStatusFilter(query *gorm.DB, column, status string) *gorm.DB {
	switch status {
	case "":
		return query
	case "online":
		return query.Where(column+" = ?", 1)
	case "offline":
		return query.Where(column+" = ?", 0)
	case "unknown":
		return query.Where("("+column+" IS NULL OR "+column+" NOT IN (?, ?))", 0, 1)
	default:
		return query
	}
}

func normalizeDeviceOptions(options DeviceListOptions) (DeviceListOptions, error) {
	if !validFilterText(options.Manufacturer, options.Model) || !validResourceSort(options.Sort, options.Order, deviceSortColumns) || options.Transport != "" && options.Transport != "UDP" && options.Transport != "TCP" || options.ProtocolVersion != "" && options.ProtocolVersion != "2016" && options.ProtocolVersion != "2022" {
		return DeviceListOptions{}, ErrInvalidListOptions
	}
	if options.Page < 0 || options.PageSize < 0 || options.PageSize > 100 || options.Status != "" && !validStatus(options.Status) || utf8.RuneCountInString(options.Keyword) > 100 || !utf8.ValidString(options.Keyword) {
		return DeviceListOptions{}, ErrInvalidListOptions
	}
	if options.Page == 0 {
		options.Page = 1
	}
	if options.PageSize == 0 {
		options.PageSize = 20
	}
	if !validPageOffset(options.Page, options.PageSize) {
		return DeviceListOptions{}, ErrInvalidListOptions
	}
	return options, nil
}

func normalizeChannelOptions(options ChannelListOptions) (ChannelListOptions, error) {
	if !validFilterText(options.Manufacturer, options.Model) || !validResourceSort(options.Sort, options.Order, channelSortColumns) || options.PTZType != nil && (*options.PTZType < 0 || *options.PTZType > 7) || options.StreamTransport != "" && !validStreamTransport(options.StreamTransport) {
		return ChannelListOptions{}, ErrInvalidListOptions
	}
	if options.Page < 0 || options.PageSize < 0 || options.PageSize > 100 || options.Status != "" && !validStatus(options.Status) || utf8.RuneCountInString(options.Keyword) > 100 || !utf8.ValidString(options.Keyword) {
		return ChannelListOptions{}, ErrInvalidListOptions
	}
	if options.Page == 0 {
		options.Page = 1
	}
	if options.PageSize == 0 {
		options.PageSize = 20
	}
	if !validPageOffset(options.Page, options.PageSize) {
		return ChannelListOptions{}, ErrInvalidListOptions
	}
	return options, nil
}

func validPageOffset(page, pageSize int) bool {
	if page < 1 || pageSize < 1 {
		return false
	}
	maxInt := int(^uint(0) >> 1)
	return page-1 <= maxInt/pageSize
}

func validStatus(status string) bool {
	return status == "online" || status == "offline" || status == "unknown"
}

func validGBCode(value string) bool {
	if len(value) != 20 || !utf8.ValidString(value) {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

func deviceFromRow(row deviceRow) Device {
	return Device{
		DeviceID:               row.DeviceID,
		Name:                   row.Name,
		Alias:                  row.Alias,
		Manufacturer:           row.Manufacturer,
		Model:                  row.Model,
		Status:                 normalizedStatus(row.Status),
		Firmware:               row.Firmware,
		Transport:              row.Transport,
		IP:                     row.IP,
		Port:                   row.Port,
		RegisterTime:           knownResourceTime(row.RegisterTime),
		RegisterExpireAt:       knownResourceTime(row.RegisterExpireAt),
		KeepaliveTime:          knownResourceTime(row.KeepaliveTime),
		KeepaliveInterval:      row.KeepaliveInterval,
		Expires:                row.Expires,
		OfflineAt:              knownResourceTime(row.OfflineAt),
		ChannelCount:           row.ChannelCount,
		OnlineChannelCount:     row.OnlineChannelCount,
		ReportedVersion:        row.ReportedVersion,
		EffectiveVersion:       row.EffectiveVersion,
		EffectiveVersionSource: row.EffectiveVersionSource,
		EffectiveVersionAt:     knownResourceTime(row.EffectiveVersionAt),
		ProtocolOverride:       row.ProtocolOverride,
		SubscribeCapability:    row.SubscribeCapability,
		SubscribeLastTest:      knownResourceTime(row.SubscribeLastTest),
		SubscribeExpiresAt:     knownResourceTime(row.SubscribeExpiresAt),
		ReportedCharset:        row.ReportedCharset,
		WireCharset:            row.WireCharset,
		ReportedCharsetAt:      knownResourceTime(row.ReportedCharsetAt),
		CreatedAt:              knownResourceTime(row.CreatedAt),
		UpdatedAt:              knownResourceTime(row.UpdatedAt),
	}
}

func channelFromRow(row channelRow) Channel {
	return Channel{
		DeviceID:                 row.DeviceID,
		ChannelID:                row.ChannelID,
		Name:                     row.Name,
		Alias:                    row.Alias,
		Manufacturer:             row.Manufacturer,
		Model:                    row.Model,
		Status:                   normalizedStatus(row.Status),
		PTZType:                  row.PTZType,
		Owner:                    row.Owner,
		CivilCode:                row.CivilCode,
		ParentID:                 row.ParentID,
		RoomType:                 row.RoomType,
		SupplyLightType:          row.SupplyLightType,
		DirectionType:            row.DirectionType,
		Resolution:               row.Resolution,
		PositionType:             row.PositionType,
		UseType:                  row.UseType,
		PhotoelectricImagingType: row.PhotoelectricImagingType,
		CapturePositionType:      row.CapturePositionType,
		StreamNumberList:         row.StreamNumberList,
		IPAddress:                row.IPAddress,
		Port:                     row.Port,
		Longitude:                row.Longitude,
		Latitude:                 row.Latitude,
		PositionSource:           row.PositionSource,
		PositionUpdatedAt:        knownResourceTime(row.PositionUpdatedAt),
		StatusEvent:              row.StatusEvent,
		StreamID:                 row.StreamID,
		OnDemandLive:             row.OnDemandLive,
		StreamTransport:          row.StreamTransport,
		AudioEnabled:             row.AudioEnabled,
		RecordingMode:            row.RecordingMode,
		CloudRecordingEnabled:    row.CloudRecordingEnabled,
		CloudRecordingState:      row.CloudRecordingState,
		CloudRecordingError:      row.CloudRecordingError,
		CloudRecordingUpdatedAt:  knownResourceTime(row.CloudRecordingUpdatedAt),
		SnapshotAt:               knownResourceTime(row.SnapshotAt),
		CreatedAt:                knownResourceTime(row.CreatedAt),
		UpdatedAt:                knownResourceTime(row.UpdatedAt),
	}
}

func normalizedStatus(status *int8) string {
	if status == nil {
		return "unknown"
	}
	switch *status {
	case 1:
		return "online"
	case 0:
		return "offline"
	default:
		return "unknown"
	}
}

const deviceSelectColumns = "d.device_id, d.name, d.alias, d.manufacturer, d.model, d.status, d.firmware, d.transport, d.ip, d.port, d.register_time, d.register_expire_at, d.keepalive_time, d.keepalive_interval, d.expires, d.offline_at, COALESCE(channel_counts.channel_count, 0) AS channel_count, COALESCE(channel_counts.online_channel_count, 0) AS online_channel_count, d.reported_version, d.effective_version, d.effective_version_source, d.effective_version_at, d.protocol_override, d.subscribe_capability, d.subscribe_last_test, d.subscribe_expires_at, d.reported_charset, d.wire_charset, d.reported_charset_at, d.created_at, d.updated_at"

const channelSelectColumns = "c.device_id, c.channel_id, c.name, c.alias, c.manufacturer, c.model, c.status, c.ptz_type, c.owner, c.civil_code, c.parent_id, c.room_type, c.supply_light_type, c.direction_type, c.resolution, c.position_type, c.use_type, c.photoelectric_imaging_type, c.capture_position_type, c.stream_number_list, c.ip_address, c.port, c.longitude, c.latitude, c.position_source, c.position_updated_at, c.status_event, c.stream_id, c.on_demand_live, c.stream_transport, c.audio_enabled, c.recording_mode, c.cloud_recording_enabled, c.cloud_recording_state, c.cloud_recording_error, c.cloud_recording_updated_at, c.snapshot_at, c.created_at, c.updated_at"

// Unknown dates are JSON null instead of invented zero timestamps.
func knownResourceTime(value *time.Time) *time.Time {
	if value == nil || value.IsZero() {
		return nil
	}
	return value
}

func (s *Service) withDeviceCounts(ctx context.Context, query *gorm.DB, departmentIDs []uint) *gorm.DB {
	// The aggregate uses the same ownership, deletion and duplicate-identity
	// rules as channelQuery. Joining it keeps list cost independent of page size.
	counts := s.db.WithContext(ctx).Table("gb_channel AS counted").Where("counted.catalog_present = ?", true).
		Select("counted.device_id, counted.owner_dept_id, COUNT(*) AS channel_count, SUM(CASE WHEN counted.status = 1 THEN 1 ELSE 0 END) AS online_channel_count").
		Where("counted.owner_dept_id IN ? AND counted.deleted_at IS NULL", departmentIDs).
		Where("NOT EXISTS (SELECT 1 FROM gb_channel AS c2 WHERE c2.device_id = counted.device_id AND c2.channel_id = counted.channel_id AND c2.deleted_at IS NULL AND c2.id <> counted.id)").
		Group("counted.device_id, counted.owner_dept_id")

	return query.Joins("LEFT JOIN (?) AS channel_counts ON channel_counts.device_id = d.device_id AND channel_counts.owner_dept_id = d.owner_dept_id", counts)
}
