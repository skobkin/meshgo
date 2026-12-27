package app

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// fixedNode is a node with a fixed position, whose frames reach the service's
// tracker.
func fixedNode(t *testing.T) (*NodeSettingsService, *settingsNode, *positionFeed) {
	t.Helper()
	service, node := profileNode(t, func(section protoreflect.Message) {
		if config, ok := section.Interface().(*generated.Config_PositionConfig); ok {
			config.FixedPosition = true
		}
	})
	feed := newPositionFeed(t, node.bus)
	service.TrackPosition(feed.tracker)

	return service, node, feed
}

// assertExported checks the coordinates of an export, and the note about them.
func assertExported(t *testing.T, service *NodeSettingsService, want *generated.Position) *generated.DeviceProfile {
	t.Helper()
	ctx, report := WithSaveReport(context.Background())
	profile, err := service.ExportProfile(ctx, mustLocalNodeTarget())
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	noted := slices.Contains(report.Skipped(), NodeProfileSkip{Section: NodeProfileSectionFixedCoordinates})
	if !proto.Equal(profile.GetFixedPosition(), want) || noted != (want == nil) {
		t.Fatalf("got %v (noted %t), want %v", profile.GetFixedPosition(), noted, want)
	}

	return profile
}

func TestExportProfileFixedPosition(t *testing.T) {
	exact := place(testLatitude, testLongitude, 40)
	elsewhere := place(testLatitude+10_000_000, testLongitude, 40)

	t.Run("then none, as after a reset", func(t *testing.T) {
		service, _, feed := fixedNode(t)
		assertExported(t, service, nil)
		feed.send(t, myInfoFrame(1), nodeInfoFrame(1, exact))
		assertExported(t, service, exact)

		feed.send(t, rebootedFrame(), myInfoFrame(1), nodeInfoFrame(1, nil))

		assertExported(t, service, nil)
	})
	t.Run("altitude 0 is left out by the node", func(t *testing.T) {
		service, _, feed := fixedNode(t)
		feed.send(t, myInfoFrame(1), nodeInfoFrame(1, exact))
		feed.send(t, myInfoFrame(1), nodeInfoFrame(1, place(testLatitude, testLongitude)))

		profile := assertExported(t, service, place(testLatitude, testLongitude))

		if profile.GetFixedPosition().Altitude != nil {
			t.Fatal("an unknown altitude must stay unset")
		}
	})
	t.Run("rounded broadcasts", func(t *testing.T) {
		service, _, feed := fixedNode(t)
		feed.send(t, myInfoFrame(1), nodeInfoFrame(1, exact), positionPacket(t, 1, sentAt(exact, 13), nil))
		assertExported(t, service, exact)

		feed.send(t, positionPacket(t, 1, sentAt(elsewhere, 13), nil))

		assertExported(t, service, nil)
	})
	t.Run("what has waited in the node follows the download", func(t *testing.T) {
		service, _, feed := fixedNode(t)
		old := func(position *generated.Position) *generated.FromRadio {
			return positionPacket(t, 1, position, func(p *generated.MeshPacket) { p.RxTime = proto.Uint32(entryTime - 600) })
		}

		feed.send(t, myInfoFrame(1), nodeInfoFrame(1, exact), old(sentAt(elsewhere, 32)), old(sentAt(elsewhere, 13)))

		assertExported(t, service, exact)
	})
	t.Run("another node is connected", func(t *testing.T) {
		service, _, feed := fixedNode(t)
		feed.send(t, myInfoFrame(1), nodeInfoFrame(1, exact))

		feed.send(t, myInfoFrame(2), nodeInfoFrame(2, elsewhere))

		assertExported(t, service, nil)
	})
	t.Run("reconnect", func(t *testing.T) {
		service, _, feed := fixedNode(t)
		feed.send(t, myInfoFrame(1), nodeInfoFrame(1, exact))

		feed.send(t, myInfoFrame(1))
		assertExported(t, service, nil)

		feed.send(t, nodeInfoFrame(1, elsewhere))
		assertExported(t, service, elsewhere)
	})
}

func TestExportProfileRightAfterTheFixedPositionWasChanged(t *testing.T) {
	exact := place(testLatitude, testLongitude, 40)
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *NodeSettingsService)
	}{
		{name: "saved", change: func(t *testing.T, service *NodeSettingsService) {
			latitude, longitude := 51.5007292, -0.1246254
			err := service.SavePositionSettings(t.Context(), mustLocalNodeTarget(), NodePositionSettings{
				FixedPosition: true, FixedLatitude: &latitude, FixedLongitude: &longitude,
			})
			if err != nil {
				t.Fatalf("save: %v", err)
			}
		}},
		{name: "removed", change: func(t *testing.T, service *NodeSettingsService) {
			err := service.SavePositionSettings(t.Context(), mustLocalNodeTarget(), NodePositionSettings{
				RemoveFixedPosition: true,
			})
			if err != nil {
				t.Fatalf("save: %v", err)
			}
		}},
		{name: "imported", change: func(t *testing.T, service *NodeSettingsService) {
			importProfile(t, service, &generated.DeviceProfile{FixedPosition: place(515007292, -1246254)})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node, feed := fixedNode(t)
			feed.send(t, myInfoFrame(1), nodeInfoFrame(1, exact))

			tc.change(t, service)
			// The fake node keeps what is written, so set the flag again.
			node.configs[generated.AdminMessage_POSITION_CONFIG] = &generated.Config{
				PayloadVariant: &generated.Config_Position{Position: &generated.Config_PositionConfig{FixedPosition: true}},
			}

			assertExported(t, service, nil)
		})
	}
}
