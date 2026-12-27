package winble

import (
	"context"
	"errors"
	"testing"
)

func TestLifetimeReport(t *testing.T) {
	life := newLifetime(func() {})
	life.report(false)
	if life.lost.Err() != nil {
		t.Fatal("a link which was never up is lost")
	}
	life.report(true)
	life.report(true)
	select {
	case <-life.connected:
	default:
		t.Fatal("not connected")
	}
	life.report(false)
	if !errors.Is(context.Cause(life.lost), ErrDisconnected) {
		t.Fatalf("cause %v", context.Cause(life.lost))
	}
}

func TestLifetimeCloseReleasesOnce(t *testing.T) {
	released := 0
	life := newLifetime(func() { released++ })
	life.close()
	life.close()
	if released != 1 {
		t.Fatalf("released %d times", released)
	}
	err := life.run(context.Background(), func(context.Context) error {
		t.Fatal("operation ran after close")

		return nil
	})
	if !errors.Is(err, ErrDisconnected) {
		t.Fatalf("got %v", err)
	}
}

func TestLifetimeReleaseWaitsForOperations(t *testing.T) {
	released := 0
	life := newLifetime(func() { released++ })

	err := life.run(context.Background(), func(ctx context.Context) error {
		life.close()
		<-ctx.Done()
		if released != 0 {
			t.Fatal("released while an operation runs")
		}

		return ctx.Err()
	})
	if !errors.Is(err, ErrDisconnected) || released != 1 {
		t.Fatalf("got %v, released %d times", err, released)
	}
}

func TestLifetimeLossKeepsObjects(t *testing.T) {
	released := 0
	life := newLifetime(func() { released++ })
	life.report(true)

	err := life.run(context.Background(), func(ctx context.Context) error {
		life.report(false)
		<-ctx.Done()

		return ctx.Err()
	})
	if !errors.Is(err, ErrDisconnected) || released != 0 {
		t.Fatalf("got %v, released %d times", err, released)
	}
	life.close()
	if released != 1 {
		t.Fatalf("released %d times", released)
	}
}

func TestLifetimeRunKeepsErrors(t *testing.T) {
	life := newLifetime(func() {})
	want := errors.New("failed")
	if err := life.run(context.Background(), func(context.Context) error { return want }); !errors.Is(err, want) {
		t.Fatalf("got %v", err)
	}
}

// A node may drop the link right after refusing access. The refusal tells more.
func TestLifetimeLossKeepsRefusedAccess(t *testing.T) {
	life := newLifetime(func() {})
	life.report(true)

	err := life.run(context.Background(), func(context.Context) error {
		life.report(false)

		return attError(0x05, nil)
	})
	if !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("got %v", err)
	}
}

func TestLifetimeCloseTwiceDuringOperation(t *testing.T) {
	released := 0
	life := newLifetime(func() { released++ })

	_ = life.run(context.Background(), func(context.Context) error {
		life.close()
		life.close()
		if released != 0 {
			t.Fatal("released while an operation runs")
		}

		return nil
	})
	if released != 1 {
		t.Fatalf("released %d times", released)
	}
}

func TestLifetimeSession(t *testing.T) {
	tests := []struct {
		name   string
		states []bool // of the session
		lost   bool
	}{
		{name: "closed first", states: []bool{false}},
		{name: "closed twice without being active", states: []bool{false, false}},
		{name: "active", states: []bool{true, true}},
		{name: "active, then closed", states: []bool{true, false}, lost: true},
		{name: "closed, active, closed", states: []bool{false, true, false}, lost: true},
		{name: "closed twice", states: []bool{true, false, false}, lost: true},
	}
	for _, test := range tests {
		life := newLifetime(func() {})
		life.report(true)
		for _, state := range test.states {
			life.reportSession(state)
		}
		if lost := life.lost.Err() != nil; lost != test.lost {
			t.Errorf("%s: lost %v", test.name, lost)
		}
	}

	life := newLifetime(func() {})
	if life.wasUp() {
		t.Fatal("up without a report")
	}
	life.reportSession(true)
	life.reportSession(false)
	if life.lost.Err() != nil {
		t.Fatal("a link which was never up is lost")
	}
}

// An operation on an object which the loss or Close has closed fails with
// RO_E_CLOSED. The lifetime reports the loss instead.
func TestLifetimeClosedObject(t *testing.T) {
	closed := hresultError(hresultClosed)
	for name, end := range map[string]func(*lifetime){
		"loss":  func(life *lifetime) { life.report(false) },
		"close": (*lifetime).close,
	} {
		life := newLifetime(func() {})
		life.report(true)
		err := life.run(context.Background(), func(context.Context) error {
			end(life)

			return closed
		})
		if !errors.Is(err, ErrDisconnected) {
			t.Errorf("%s: got %v", name, err)
		}
		if err := life.run(context.Background(), func(context.Context) error { return closed }); !errors.Is(err, ErrDisconnected) {
			t.Errorf("after %s: got %v", name, err)
		}
	}
}
