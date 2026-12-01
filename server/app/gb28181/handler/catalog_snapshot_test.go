package handler

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func newCatalogSnapshotFixture(t *testing.T) (*gorm.DB, string, []string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	seedCatalogAuthority(t, db)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbDevice{}, &gbmodels.GbChannel{},
		&gbmodels.GbCatalogNode{}, &gbmodels.GbChannelMount{}, &gbmodels.GbAnomalyRecord{}))
	const device = "34020000002000000001"
	require.NoError(t, db.Create(&gbmodels.GbDevice{DeviceID: device, OwnerDeptID: 1}).Error)
	previous := catalogprogress.Default
	catalogprogress.Default = catalogprogress.NewTracker(time.Minute, time.Minute)
	SetCatalogPipeline(catalog.New(db))
	catalogAgg.reset()
	t.Cleanup(func() {
		SetCatalogPipeline(nil)
		catalogAgg.reset()
		catalogprogress.Default = previous
	})
	codes := []string{"37011200001310000001", "37011200001310000002", "37011200001310000003", "37011200001310000004",
		"37011200001310000005", "37011200001310000006", "37011200001310000007", "37011200001310000008"}
	HandleCatalogResponse(context.Background(), catalogResponseBody(1, 8, device, codes...), device, "seed", "1")
	assertCatalogChannelCount(t, db, 8)
	return db, device, codes
}

func assertCatalogChannelCount(t *testing.T, db *gorm.DB, expected int64) {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Count(&count).Error)
	require.Equal(t, expected, count)
}

func TestCatalogSnapshotAutomaticQueryReconcilesEightChannelsToOne(t *testing.T) {
	db, device, codes := newCatalogSnapshotFixture(t)
	catalogprogress.Default.BeginQuery(device, 2, "")
	HandleCatalogResponse(context.Background(), catalogResponseBody(2, 1, device, codes[0]), device, "automatic", "1")
	assertCatalogChannelCount(t, db, 1)
	var physical int64
	require.NoError(t, db.Unscoped().Model(&gbmodels.GbChannel{}).Count(&physical).Error)
	require.EqualValues(t, 8, physical, "withdrawal preserves historical channel records")
}

func TestCatalogSnapshotWaitsForAllChunksAndRejectsOldOrCompletedQueries(t *testing.T) {
	db, device, codes := newCatalogSnapshotFixture(t)
	catalogprogress.Default.BeginQuery(device, 2, "")
	HandleCatalogResponse(context.Background(), catalogResponseBody(2, 2, device, codes[0]), device, "first", "1")
	assertCatalogChannelCount(t, db, 8)
	// A newer query supersedes the partial snapshot.
	catalogprogress.Default.BeginQuery(device, 3, "")
	HandleCatalogResponse(context.Background(), catalogResponseBody(3, 1, device, codes[2]), device, "newer", "1")
	assertCatalogChannelCount(t, db, 1)
	HandleCatalogResponse(context.Background(), catalogResponseBody(2, 2, device, codes[1]), device, "old", "1")
	HandleCatalogResponse(context.Background(), catalogResponseBody(3, 1, device, codes[3]), device, "replay", "1")
	HandleCatalogResponse(context.Background(), catalogResponseBody(999, 1, device, codes[4]), device, "unknown", "1")
	var current []gbmodels.GbChannel
	require.NoError(t, db.Find(&current).Error)
	require.Len(t, current, 1)
	require.Equal(t, codes[2], current[0].ChannelID)
}

func TestCatalogSnapshotUntrustedResponseDoesNotWithdrawChannels(t *testing.T) {
	for _, variant := range []string{"missing total", "bad Num", "excess items", "untracked", "send failed"} {
		t.Run(variant, func(t *testing.T) {
			db, device, codes := newCatalogSnapshotFixture(t)
			body := catalogResponseBody(2, 1, device, codes[0])
			if variant != "untracked" {
				catalogprogress.Default.BeginQuery(device, 2, "")
			}
			switch variant {
			case "missing total":
				body = []byte(strings.Replace(string(body), "<SumNum>1</SumNum>", "", 1))
			case "bad Num":
				body = []byte(strings.Replace(string(body), `Num="1"`, `Num="2"`, 1))
			case "excess items":
				body = catalogResponseBody(2, 1, device, codes[0], codes[1])
			case "send failed":
				catalogprogress.Default.FailQuery(device, 2, errors.New("send failed"))
			}
			HandleCatalogResponse(context.Background(), body, device, "unsafe", "1")
			assertCatalogChannelCount(t, db, 8)
		})
	}
}

func TestCatalogSnapshotExplicitEmptyWithdrawsAllButMissingTotalDoesNot(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "omitted", true: "explicit zero"}[explicit], func(t *testing.T) {
			db, device, _ := newCatalogSnapshotFixture(t)
			catalogprogress.Default.BeginQuery(device, 2, "")
			body := catalogResponseBody(2, 0, device)
			if !explicit {
				body = []byte(strings.Replace(string(body), "<SumNum>0</SumNum>", "", 1))
			}
			HandleCatalogResponse(context.Background(), body, device, "empty", "1")
			if explicit {
				assertCatalogChannelCount(t, db, 0)
			} else {
				assertCatalogChannelCount(t, db, 8)
			}
		})
	}
}

func TestCatalogSnapshotPersistenceFailuresAreReportedAndDoNotWithdraw(t *testing.T) {
	for _, failure := range []string{"ingest", "reconcile"} {
		t.Run(failure, func(t *testing.T) {
			db, device, codes := newCatalogSnapshotFixture(t)
			operation := catalogprogress.Default.Start(device)
			catalogprogress.Default.BeginQuery(device, 2, operation.Snapshot.OperationID)
			if failure == "ingest" {
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:fail_channel", func(tx *gorm.DB) {
					if tx.Statement.Table == "gb_channel" {
						tx.AddError(errors.New("channel update failed"))
					}
				}))
			} else {
				require.NoError(t, db.Migrator().DropTable(&gbmodels.GbChannelVideoShare{}))
			}
			HandleCatalogResponse(context.Background(), catalogResponseBody(2, 1, device, codes[0]), device, "failed", "1")
			assertCatalogChannelCount(t, db, 8)
			progress, ok := catalogprogress.Default.Get(operation.Snapshot.OperationID)
			require.True(t, ok)
			require.Equal(t, catalogprogress.StatusFailed, progress.Status)
			require.NotEmpty(t, progress.ErrorMessage)
		})
	}
}

func TestCatalogSnapshotCommitSerializesWithNewQueryRegistration(t *testing.T) {
	db, device, codes := newCatalogSnapshotFixture(t)
	tracker := catalogprogress.Default
	tracker.BeginQuery(device, 2, "")
	blocked, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:block_snapshot", func(tx *gorm.DB) {
		if tx.Statement.Table == "gb_device" {
			once.Do(func() { close(blocked) })
			<-release
		}
	}))
	committed := make(chan struct{})
	go func() {
		HandleCatalogResponse(context.Background(), catalogResponseBody(2, 1, device, codes[0]), device, "older", "1")
		close(committed)
	}()
	select {
	case <-blocked:
	case <-time.After(time.Second):
		close(release)
		<-committed
		t.Fatal("snapshot did not enter ingestion")
	}
	started, registered := make(chan struct{}), make(chan struct{})
	go func() {
		close(started)
		unlock := tracker.LockDevice(device)
		defer unlock()
		tracker.BeginQuery(device, 3, "")
		close(registered)
	}()
	<-started
	select {
	case <-registered:
		t.Error("query registered before older snapshot commit finished")
	default:
	}
	close(release)
	<-committed
	<-registered
	HandleCatalogResponse(context.Background(), catalogResponseBody(3, 1, device, codes[1]), device, "newer", "1")
	HandleCatalogResponse(context.Background(), catalogResponseBody(2, 1, device, codes[0]), device, "late", "1")
	var current []gbmodels.GbChannel
	require.NoError(t, db.Find(&current).Error)
	require.Len(t, current, 1)
	require.Equal(t, codes[1], current[0].ChannelID)
}

func TestCatalogSnapshotMergesNewerNotificationMembershipAndState(t *testing.T) {
	db, device, codes := newCatalogSnapshotFixture(t)
	tracker := catalogprogress.Default
	tracker.BeginQuery(device, 2, "")
	pipeline := getCatalogPipeline()
	sender := catalog.Sender{SourceDeviceID: device, OwnerDeptID: 1}
	const added = "37011200001310000009"
	require.NoError(t, pipeline.IngestDelta(t.Context(), sender, "UPDATE", catalog.CatalogItem{DeviceID: codes[1], Name: "newer notify name", StatusOn: false}))
	require.NoError(t, pipeline.IngestDelta(t.Context(), sender, "ADD", catalog.CatalogItem{DeviceID: added, Name: "new channel", StatusOn: true}))
	require.NoError(t, pipeline.IngestDelta(t.Context(), sender, "DEL", catalog.CatalogItem{DeviceID: codes[0]}))
	// The older full response still includes the deleted channel and older ON/name.
	HandleCatalogResponse(t.Context(), catalogResponseBody(2, 2, device, codes[0], codes[1]), device, "full", "1")
	var current []gbmodels.GbChannel
	require.NoError(t, db.Order("channel_id").Find(&current).Error)
	require.Len(t, current, 2)
	require.Equal(t, codes[1], current[0].ChannelID)
	require.Equal(t, "newer notify name", current[0].Name)
	require.Equal(t, gbmodels.ChannelStatusOffline, current[0].Status)
	require.Equal(t, added, current[1].ChannelID)
}

func TestCatalogSnapshotEmptyPreservesChannelAddedAfterQueryStarted(t *testing.T) {
	db, device, _ := newCatalogSnapshotFixture(t)
	catalogprogress.Default.BeginQuery(device, 2, "")
	const added = "37011200001310000009"
	require.NoError(t, getCatalogPipeline().IngestDelta(t.Context(), catalog.Sender{SourceDeviceID: device, OwnerDeptID: 1},
		"ADD", catalog.CatalogItem{DeviceID: added, StatusOn: true}))
	HandleCatalogResponse(t.Context(), catalogResponseBody(2, 0, device), device, "empty", "1")
	var current []gbmodels.GbChannel
	require.NoError(t, db.Find(&current).Error)
	require.Len(t, current, 1)
	require.Equal(t, added, current[0].ChannelID)
}

func TestCatalogSnapshotPreservesStatusNotificationForNewChannel(t *testing.T) {
	for _, event := range []string{"OFF", "VLOST", "DEFECT"} {
		t.Run(event, func(t *testing.T) {
			db, device, _ := newCatalogSnapshotFixture(t)
			const code = "37011200001320000099"
			const unknown = "37011200001320000098"
			catalogprogress.Default.BeginQuery(device, 2, "")
			p := catalog.New(db)
			sender := catalog.Sender{SourceDeviceID: device, OwnerDeptID: 1}
			require.NoError(t, p.IngestDelta(t.Context(), sender, event, catalog.CatalogItem{DeviceID: code}))
			require.NoError(t, p.IngestDelta(t.Context(), sender, "ON", catalog.CatalogItem{DeviceID: unknown}))
			HandleCatalogResponse(t.Context(), catalogResponseBody(2, 1, device, code), device, "new-channel", "1")
			var ch gbmodels.GbChannel
			require.NoError(t, db.Where("channel_id = ?", code).Take(&ch).Error)
			require.Equal(t, gbmodels.ChannelStatusOffline, ch.Status, "较新状态通知必须覆盖创建前的旧快照状态")
			expectedEvent := event
			if event == "OFF" {
				expectedEvent = ""
			}
			require.Equal(t, expectedEvent, ch.StatusEvent)
			assertCatalogChannelCount(t, db, 1)
		})
	}
}
