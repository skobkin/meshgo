package ui

import (
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	updates "github.com/skobkin/go4updates"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestStartUIEventListenersStopPreventsFurtherCallbacks(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	messageBus := bus.New(logger)
	defer messageBus.Close()

	var connEvents atomic.Int64
	var nodeEvents atomic.Int64
	var downloadEvents atomic.Int64
	stop := startUIEventListeners(
		messageBus,
		func(_ busmsg.ConnectionStatus) {
			connEvents.Add(1)
		},
		func() {
			nodeEvents.Add(1)
		},
		func() {
			downloadEvents.Add(1)
		},
	)

	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected})
	messageBus.Publish(bus.TopicNodeStoreChanged, domain.NodeStoreChanged{})
	messageBus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})

	waitForCondition(t, func() bool {
		return connEvents.Load() == 1 && nodeEvents.Load() == 1 && downloadEvents.Load() == 1
	})

	stop()

	connBefore := connEvents.Load()
	nodeBefore := nodeEvents.Load()
	downloadBefore := downloadEvents.Load()
	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateDisconnected})
	messageBus.Publish(bus.TopicNodeStoreChanged, domain.NodeStoreChanged{})
	messageBus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
	time.Sleep(100 * time.Millisecond)

	if connEvents.Load() != connBefore {
		t.Fatalf("expected no new connection callbacks after stop: before=%d after=%d", connBefore, connEvents.Load())
	}
	if nodeEvents.Load() != nodeBefore {
		t.Fatalf("expected no new node callbacks after stop: before=%d after=%d", nodeBefore, nodeEvents.Load())
	}
	if downloadEvents.Load() != downloadBefore {
		t.Fatalf("expected no new download callbacks after stop: before=%d after=%d", downloadBefore, downloadEvents.Load())
	}
}

func TestStartUIEventListenersNilBusReturnsNoopStop(t *testing.T) {
	stop := startUIEventListeners(nil, nil, nil, nil)
	stop()
	stop()
}

func TestStartUpdateSnapshotListenerStopPreventsFurtherCallbacks(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	messageBus := bus.New(logger)
	defer messageBus.Close()

	var calls atomic.Int64
	stop := startUpdateSnapshotListener(messageBus, func(_ updates.Result) {
		calls.Add(1)
	})

	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{CurrentVersion: "0.6.0"})
	waitForCondition(t, func() bool {
		return calls.Load() == 1
	})

	stop()

	before := calls.Load()
	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{CurrentVersion: "0.7.0"})
	time.Sleep(100 * time.Millisecond)

	if calls.Load() != before {
		t.Fatalf("expected no new update callbacks after stop: before=%d after=%d", before, calls.Load())
	}
}
