package ui

import (
	"time"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// The fixtures of issue #161. Routes are in transmission order.
const (
	tracerouteFixtureLocalID  = "!d4c15d14"
	tracerouteFixtureTargetID = "!0acb125c"
	tracerouteFixtureKnkrID   = "!3f36a949"
	tracerouteFixtureAsolID   = "!978c4f4d"
	// Deliberately absent from the node store.
	tracerouteFixtureUnstoredID = "!dc96475a"
)

type tracerouteFixture struct {
	name   string
	update busmsg.TracerouteUpdate
}

func tracerouteFixtureNodes() []domain.Node {
	unmessageable := true

	return []domain.Node{
		{NodeID: tracerouteFixtureLocalID, ShortName: "smp", LongName: "SMP"},
		{NodeID: tracerouteFixtureKnkrID, ShortName: "knkr", LongName: "nearly sphrbrd kanaker"},
		{NodeID: tracerouteFixtureTargetID, ShortName: "omv", LongName: "omavel"},
		{NodeID: tracerouteFixtureAsolID, ShortName: "ASOL", LongName: "Alex Solar", IsUnmessageable: &unmessageable},
	}
}

func tracerouteFixtureStore() *domain.NodeStore {
	store := domain.NewNodeStore()
	for _, node := range tracerouteFixtureNodes() {
		store.Upsert(node)
	}

	return store
}

func tracerouteFixtures() []tracerouteFixture {
	const (
		local    = tracerouteFixtureLocalID
		target   = tracerouteFixtureTargetID
		knkr     = tracerouteFixtureKnkrID
		asol     = tracerouteFixtureAsolID
		unstored = tracerouteFixtureUnstoredID
	)

	return []tracerouteFixture{
		newTracerouteFixture("01-asymmetric", busmsg.TracerouteStatusCompleted, 4400*time.Millisecond, busmsg.TracerouteUpdate{
			ForwardRoute: []string{local, knkr, unstored, target},
			ForwardSNR:   []int32{-43, -43, -26},
			ReturnRoute:  []string{target, asol, knkr, local},
			ReturnSNR:    []int32{-33, -23, -31},
		}),
		newTracerouteFixture("02-unequal", busmsg.TracerouteStatusCompleted, 5100*time.Millisecond, busmsg.TracerouteUpdate{
			ForwardRoute: []string{local, knkr, unstored, target},
			ForwardSNR:   []int32{-43, -43, -26},
			ReturnRoute:  []string{target, knkr, local},
			ReturnSNR:    []int32{-33, -31},
		}),
		newTracerouteFixture("03-symmetric", busmsg.TracerouteStatusCompleted, 3800*time.Millisecond, busmsg.TracerouteUpdate{
			ForwardRoute: []string{local, knkr, asol, target},
			ForwardSNR:   []int32{-43, -33, -26},
			ReturnRoute:  []string{target, asol, knkr, local},
			ReturnSNR:    []int32{-33, -23, -31},
		}),
		newTracerouteFixture("04-direct", busmsg.TracerouteStatusCompleted, 1200*time.Millisecond, busmsg.TracerouteUpdate{
			ForwardRoute: []string{local, target},
			ForwardSNR:   []int32{-49},
			ReturnRoute:  []string{target, local},
			ReturnSNR:    []int32{-27},
		}),
		newTracerouteFixture("05-waiting", busmsg.TracerouteStatusProgress, 12*time.Second, busmsg.TracerouteUpdate{}),
		newTracerouteFixture("06-partial-timeout", busmsg.TracerouteStatusTimedOut, 60*time.Second, busmsg.TracerouteUpdate{
			ForwardRoute: []string{local, knkr, unstored, target},
			ForwardSNR:   []int32{-43, -128, -26},
			Error:        "traceroute request timed out",
		}),
		newTracerouteFixture("07-missing-data", busmsg.TracerouteStatusCompleted, 5400*time.Millisecond, busmsg.TracerouteUpdate{
			ForwardRoute: []string{local, knkr, unstored, target},
			ForwardSNR:   []int32{-43, -128, -26},
			ReturnRoute:  []string{target, asol, knkr, local},
			ReturnSNR:    []int32{-33, -23},
		}),
	}
}

func newTracerouteFixture(
	name string,
	status busmsg.TracerouteStatus,
	elapsed time.Duration,
	update busmsg.TracerouteUpdate,
) tracerouteFixture {
	update.RequestID = 1
	update.TargetNodeID = tracerouteFixtureTargetID
	update.Status = status
	update.StartedAt = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	update.UpdatedAt = update.StartedAt.Add(elapsed)
	update.DurationMS = elapsed.Milliseconds()
	if status != busmsg.TracerouteStatusProgress {
		update.CompletedAt = update.UpdatedAt
	}

	return tracerouteFixture{name: name, update: update}
}
