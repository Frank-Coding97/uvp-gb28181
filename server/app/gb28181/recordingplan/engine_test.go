package recordingplan

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/play"
	"uvplatform.com/uvp-gb28181/app/gb28181/recordingplan/schedule"
	"uvplatform.com/uvp-gb28181/app/gb28181/stream"
)

func TestEngineReturnsGapCloseFailureToScheduler(t *testing.T) {
	db := newRepositoryTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.GbChannel{}))
	now := time.Date(2026, 9, 14, 11, 30, 0, 0, time.UTC)
	channel := models.GbChannel{DeviceID: "D", ChannelID: "C", Status: models.ChannelStatusOnline, RecordingMode: models.RecordingModeContinuous}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Create(&models.GbRecordingPlanChannelState{
		ChannelID: channel.ID, DesiredState: models.RecordingDesiredRecording,
		ActualState: models.RecordingStateRecording, ReconcileAt: now.Add(-time.Second),
	}).Error)
	require.NoError(t, db.Create(&models.GbRecordingPlanGap{
		ChannelID: channel.ID, StartedAt: now.Add(-time.Minute), ReasonCode: ReasonDeviceOffline,
	}).Error)
	injected := errors.New("injected gap close failure")
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:reject_gap_close", func(tx *gorm.DB) {
		if tx.Statement.Table == "gb_recording_plan_gap" {
			_ = tx.AddError(injected) // AddError mutates tx; the returned *DB is intentionally unused.
		}
	}))
	engine := NewEngine(db, &fakeChannelOperator{}, EngineOptions{Now: func() time.Time { return now }})
	require.ErrorIs(t, engine.Dispatch(context.Background()), injected)
}

func TestEngineRecoversInsideScheduleAndKeepsOutsideStopped(t *testing.T) {
	db := newRepositoryTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.GbChannel{}))
	now := time.Date(2026, 8, 31, 9, 0, 0, 0, schedule.BeijingLocation())
	plan := models.GbRecordingPlan{Name: "上午", Status: 1, Version: 1, OwnerDeptID: 1}
	require.NoError(t, db.Create(&plan).Error)
	require.NoError(t, db.Create(&models.GbRecordingPlanPeriod{PlanID: plan.ID, Weekday: 1, StartSlot: 16, EndSlot: 20}).Error)
	inside := models.GbChannel{DeviceID: "D", ChannelID: "C1", OwnerDeptID: 1, Status: models.ChannelStatusOnline, RecordingMode: models.RecordingModeScheduled}
	outside := models.GbChannel{DeviceID: "D", ChannelID: "C2", OwnerDeptID: 1, Status: models.ChannelStatusOnline, RecordingMode: models.RecordingModeScheduled}
	require.NoError(t, db.Create(&inside).Error)
	require.NoError(t, db.Create(&outside).Error)
	require.NoError(t, db.Create(&[]models.GbRecordingPlanBinding{{PlanID: plan.ID, ChannelID: inside.ID, OwnerDeptID: 1, AssignedAt: now}, {PlanID: plan.ID, ChannelID: outside.ID, OwnerDeptID: 1, AssignedAt: now}}).Error)
	for _, channel := range []models.GbChannel{inside, outside} {
		require.NoError(t, db.Create(&models.GbRecordingPlanChannelState{ChannelID: channel.ID, PlanID: &plan.ID, PlanVersion: 1, DesiredState: models.RecordingDesiredIdle, ActualState: models.RecordingStateIdle, ReconcileAt: now.Add(-time.Second)}).Error)
	}
	operator := &fakeChannelOperator{}
	engine := NewEngine(db, operator, EngineOptions{InstanceID: "test", BatchSize: 10, Now: func() time.Time { return now }})
	require.NoError(t, engine.Dispatch(context.Background()))
	require.ElementsMatch(t, []uint{inside.ID, outside.ID}, operator.started, "both share the same currently matching plan")

	now = now.Add(2 * time.Hour)
	require.NoError(t, engine.Heal(context.Background()))
	require.ElementsMatch(t, []uint{inside.ID, outside.ID}, operator.stopped)
}

func TestEngineDisabledDoesNotPullStreams(t *testing.T) {
	db := newRepositoryTestDB(t)
	operator := &fakeChannelOperator{}
	engine := NewEngine(db, operator, EngineOptions{Enabled: boolPointer(false)})
	require.NoError(t, engine.Heal(context.Background()))
	require.NoError(t, engine.Dispatch(context.Background()))
	require.Empty(t, operator.started)
}

func TestEngineCatalogWithdrawalStopsExistingPlanAndKeepsConfiguration(t *testing.T) {
	db := newRepositoryTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.GbChannel{}))
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	channel := models.GbChannel{DeviceID: "device", ChannelID: "channel", Status: models.ChannelStatusOnline, RecordingMode: models.RecordingModeContinuous}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Model(&channel).Update("catalog_present", false).Error)
	require.NoError(t, db.Create(&models.GbRecordingPlanChannelState{ChannelID: channel.ID,
		DesiredState: models.RecordingDesiredRecording, ActualState: models.RecordingStateRecording, ReconcileAt: now.Add(-time.Second),
	}).Error)
	operator := &fakeChannelOperator{}
	engine := NewEngine(db, operator, EngineOptions{InstanceID: "catalog-withdrawal", Now: func() time.Time { return now }})
	require.NoError(t, engine.Dispatch(context.Background()))
	require.Equal(t, []uint{channel.ID}, operator.stopped)
	require.Empty(t, operator.started)
	var stored models.GbChannel
	require.NoError(t, db.Unscoped().First(&stored, channel.ID).Error)
	require.Equal(t, models.RecordingModeContinuous, stored.RecordingMode)
}

func TestEngineRetriesFailedStopUntilItSucceeds(t *testing.T) {
	db := newRepositoryTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.GbChannel{}))
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, schedule.BeijingLocation())
	plan := models.GbRecordingPlan{Name: "已停用", Status: 0, Version: 1, OwnerDeptID: 1}
	require.NoError(t, db.Create(&plan).Error)
	channel := models.GbChannel{DeviceID: "D-stop-retry", ChannelID: "C-stop-retry", OwnerDeptID: 1, Status: models.ChannelStatusOnline, RecordingMode: models.RecordingModeScheduled}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Create(&models.GbRecordingPlanBinding{PlanID: plan.ID, ChannelID: channel.ID, OwnerDeptID: 1, AssignedAt: now}).Error)
	require.NoError(t, db.Create(&models.GbRecordingPlanChannelState{
		ChannelID: channel.ID, PlanID: &plan.ID, PlanVersion: plan.Version,
		DesiredState: models.RecordingDesiredIdle, ActualState: models.RecordingStateStopping,
		ReconcileAt: now.Add(-time.Second),
	}).Error)

	operator := &stopRetryOperator{errors: []error{errors.New("stop failed 1"), errors.New("stop failed 2")}}
	engine := NewEngine(db, operator, EngineOptions{InstanceID: "stop-retry", Now: func() time.Time { return now }})

	for attempt := 0; attempt < 2; attempt++ {
		require.NoError(t, engine.Dispatch(context.Background()))
		var state models.GbRecordingPlanChannelState
		require.NoError(t, db.First(&state, "channel_id = ?", channel.ID).Error)
		require.Equal(t, models.RecordingStateStopping, state.ActualState)
		require.Equal(t, attempt+1, state.AttemptCount)
		now = now.Add(2 * time.Minute)
	}

	require.NoError(t, engine.Dispatch(context.Background()))
	var state models.GbRecordingPlanChannelState
	require.NoError(t, db.First(&state, "channel_id = ?", channel.ID).Error)
	require.Equal(t, models.RecordingStateIdle, state.ActualState)
	require.Zero(t, state.AttemptCount)
	require.Equal(t, 3, operator.calls)

	var executions []models.GbRecordingPlanExecution
	require.NoError(t, db.Where("channel_id = ? AND action = ?", channel.ID, ActionStop).Order("id").Find(&executions).Error)
	require.Len(t, executions, 3)
	require.Equal(t, "failed", executions[0].Result)
	require.Equal(t, "failed", executions[1].Result)
	require.Equal(t, "success", executions[2].Result)
}

func TestEngineDeviceEventsAdvanceReconcileAndTrackOfflineGapIdempotently(t *testing.T) {
	db := newRepositoryTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.GbChannel{}))
	now := time.Date(2026, 8, 31, 9, 0, 0, 0, schedule.BeijingLocation())
	channel := models.GbChannel{DeviceID: "D-event", ChannelID: "C", OwnerDeptID: 1, Status: models.ChannelStatusOffline, RecordingMode: models.RecordingModeContinuous}
	require.NoError(t, db.Create(&channel).Error)
	state := models.GbRecordingPlanChannelState{ChannelID: channel.ID, DesiredState: models.RecordingDesiredRecording, ActualState: models.RecordingStateRecording, ReconcileAt: now.Add(time.Hour)}
	require.NoError(t, db.Create(&state).Error)
	engine := NewEngine(db, &fakeChannelOperator{}, EngineOptions{Now: func() time.Time { return now }})
	engine.DeviceStatusChanged(context.Background(), "D-event", false, "HEARTBEAT_TIMEOUT")
	engine.DeviceStatusChanged(context.Background(), "D-event", false, "HEARTBEAT_TIMEOUT")
	var stored models.GbRecordingPlanChannelState
	require.NoError(t, db.First(&stored, "channel_id = ?", channel.ID).Error)
	require.Equal(t, models.RecordingStateWaitingDevice, stored.ActualState)
	require.True(t, now.Equal(stored.ReconcileAt))
	var gaps int64
	require.NoError(t, db.Model(&models.GbRecordingPlanGap{}).Where("channel_id = ? AND ended_at IS NULL", channel.ID).Count(&gaps).Error)
	require.EqualValues(t, 1, gaps)

	require.NoError(t, db.Model(&models.GbChannel{}).Where("id = ?", channel.ID).Update("status", models.ChannelStatusOnline).Error)
	engine.DeviceStatusChanged(context.Background(), "D-event", true, "HEARTBEAT_RECOVERED")
	require.NoError(t, engine.Dispatch(context.Background()))
	require.NoError(t, db.Model(&models.GbRecordingPlanGap{}).Where("channel_id = ? AND ended_at IS NULL", channel.ID).Count(&gaps).Error)
	require.Zero(t, gaps)
}

func TestEngineDebouncesMediaLossAndIgnoresLateOldGenerationEvent(t *testing.T) {
	db := newRepositoryTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.GbChannel{}))
	now := time.Date(2026, 8, 31, 9, 0, 0, 0, schedule.BeijingLocation())
	channel := models.GbChannel{DeviceID: "D", ChannelID: "C", Status: models.ChannelStatusOnline, RecordingMode: models.RecordingModeContinuous}
	require.NoError(t, db.Create(&channel).Error)
	state := models.GbRecordingPlanChannelState{ChannelID: channel.ID, DesiredState: models.RecordingDesiredRecording, ActualState: models.RecordingStateRecording, StreamID: "stream", Generation: 3, ReconcileAt: now.Add(time.Hour)}
	require.NoError(t, db.Create(&state).Error)
	operator := &fakeChannelOperator{}
	current := &fakeLiveCurrent{ref: stream.LiveRef{StreamID: "stream", Generation: 3}, exists: true}
	engine := NewEngine(db, operator, EngineOptions{Now: func() time.Time { return now }})
	engine.SetLiveCurrentProvider(current)

	require.NoError(t, engine.ObserveStream(context.Background(), "stream", false))
	now = now.Add(2 * time.Second)
	require.NoError(t, engine.Dispatch(context.Background()))
	require.Empty(t, operator.started, "late unregister for old generation must not restart current live")

	current.exists = false
	for i := 0; i < 20; i++ {
		require.NoError(t, engine.ObserveStream(context.Background(), "stream", false))
	}
	now = now.Add(2 * time.Second)
	require.NoError(t, engine.Dispatch(context.Background()))
	require.Len(t, operator.started, 1)
	var gaps int64
	require.NoError(t, db.Model(&models.GbRecordingPlanGap{}).Where("channel_id = ?", channel.ID).Count(&gaps).Error)
	require.EqualValues(t, 1, gaps)
}

type fakeChannelOperator struct {
	mu               sync.Mutex
	started, stopped []uint
}

type stopRetryOperator struct {
	errors []error
	calls  int
}

func (o *stopRetryOperator) Start(context.Context, ChannelTarget) (*play.Result, error) {
	return nil, errors.New("unexpected start while stopping")
}

func (o *stopRetryOperator) Stop(context.Context, uint) error {
	o.calls++
	if len(o.errors) == 0 {
		return nil
	}
	err := o.errors[0]
	o.errors = o.errors[1:]
	return err
}

func (f *fakeChannelOperator) Start(_ context.Context, target ChannelTarget) (*play.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, target.ID)
	return &play.Result{StreamID: target.ChannelCode, SSRC: "1", Generation: 1}, nil
}
func (f *fakeChannelOperator) Stop(_ context.Context, channelID uint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, channelID)
	return nil
}

func boolPointer(value bool) *bool { return &value }

type fakeLiveCurrent struct {
	ref    stream.LiveRef
	exists bool
}

func (f *fakeLiveCurrent) CurrentLiveRef(string) (stream.LiveRef, bool) { return f.ref, f.exists }
