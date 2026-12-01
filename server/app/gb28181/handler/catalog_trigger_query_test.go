package handler

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
)

type catalogQuerySend struct {
	query      manscdp.CatalogQuery
	registered bool
}

type catalogQuerySender struct {
	tracker *catalogprogress.Tracker
	sent    chan catalogQuerySend
	err     error
}

func (s *catalogQuerySender) SendMessage(_ context.Context, deviceID, _, _ string, body []byte) error {
	head, err := manscdp.ParseHead(body)
	if err != nil {
		return err
	}
	sn, err := strconv.Atoi(head.SN)
	if err != nil {
		return err
	}
	query := manscdp.CatalogQuery{DeviceID: head.DeviceID, CmdType: head.CmdType, SN: sn}
	tracked, accepted := s.tracker.AcceptQuery(deviceID, query.SN)
	s.sent <- catalogQuerySend{query: query, registered: tracked && accepted}
	return s.err
}

func TestCatalogTriggersShareSNAndRegisterBeforeSend(t *testing.T) {
	previous := catalogprogress.Default
	tracker := catalogprogress.NewTracker(time.Minute, time.Minute)
	catalogprogress.Default = tracker
	t.Cleanup(func() { catalogprogress.Default = previous })
	sender := &catalogQuerySender{tracker: tracker, sent: make(chan catalogQuerySend, 2)}
	first, second := &uacCatalogTrigger{uac: sender}, &uacCatalogTrigger{uac: sender}
	first.Trigger(context.Background(), "device", "127.0.0.1:5060", "UDP")
	var firstSend, secondSend catalogQuerySend
	select {
	case firstSend = <-sender.sent:
	case <-time.After(time.Second):
		t.Fatal("first Catalog query was not sent")
	}
	require.True(t, firstSend.registered)
	second.Trigger(context.Background(), "device", "127.0.0.1:5060", "UDP")
	select {
	case secondSend = <-sender.sent:
	case <-time.After(time.Second):
		t.Fatal("second Catalog query was not sent")
	}
	require.True(t, secondSend.registered)
	require.NotEqual(t, firstSend.query.SN, secondSend.query.SN)
	require.Positive(t, secondSend.query.SN)
	require.LessOrEqual(t, secondSend.query.SN, 999999)
	_, accepted := tracker.AcceptQuery("device", firstSend.query.SN)
	require.False(t, accepted)
}

func TestCatalogTriggerSendFailureRejectsLateSnapshot(t *testing.T) {
	previous := catalogprogress.Default
	tracker := catalogprogress.NewTracker(time.Minute, time.Minute)
	catalogprogress.Default = tracker
	t.Cleanup(func() { catalogprogress.Default = previous })
	sender := &catalogQuerySender{tracker: tracker, sent: make(chan catalogQuerySend, 1), err: errors.New("send failed")}
	trigger := &uacCatalogTrigger{uac: sender}
	operation := tracker.Start("failed-device")
	trigger.Trigger(catalogprogress.WithOperationID(context.Background(), operation.Snapshot.OperationID), "failed-device", "127.0.0.1:5060", "UDP")
	var sent catalogQuerySend
	select {
	case sent = <-sender.sent:
	case <-time.After(time.Second):
		t.Fatal("Catalog query was not attempted")
	}
	require.Eventually(t, func() bool {
		_, accepted := tracker.AcceptQuery("failed-device", sent.query.SN)
		return !accepted
	}, time.Second, time.Millisecond)
	progress, _ := tracker.Get(operation.Snapshot.OperationID)
	require.Equal(t, catalogprogress.StatusFailed, progress.Status)
}
