package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func adminKind(message *generated.AdminMessage) string {
	switch {
	case message.GetBeginEditSettings():
		return "begin"
	case message.GetCommitEditSettings():
		return "commit"
	case message.GetSetOwner() != nil:
		return "owner"
	case message.GetSetConfig() != nil:
		return "config"
	case message.GetSetChannel() != nil:
		return "channel"
	default:
		return "other"
	}
}

func writtenTo(node *settingsNode) []string {
	var out []string
	for _, sent := range node.written() {
		out = append(out, adminKind(sent.message)+"@"+stringFromUint32(sent.to))
	}

	return out
}

func saveOwnerWithShortTimeout(t *testing.T, service *NodeSettingsService, target NodeSettingsTarget) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	return service.SaveUserSettings(ctx, target, NodeUserSettings{LongName: "n"})
}

func TestSaveFollowsANewNodeNumber(t *testing.T) {
	tests := []struct {
		name string
		hook func(node *settingsNode) func(sentAdmin) bool
		want []string
	}{
		{
			// No acknowledgement comes from the old number.
			name: "before the acknowledgement",
			hook: func(node *settingsNode) func(sentAdmin) bool {
				return func(sent sentAdmin) bool {
					if adminKind(sent.message) != "owner" || sent.to != 1 {
						return false
					}
					node.renumber()

					return true
				}
			},
			want: []string{"begin@1", "owner@1", "owner@2", "commit@2"},
		},
		{
			name: "after the acknowledgement",
			hook: func(node *settingsNode) func(sentAdmin) bool {
				return func(sent sentAdmin) bool {
					if adminKind(sent.message) != "commit" || sent.to != 1 {
						return false
					}
					node.renumber()

					return true
				}
			},
			want: []string{"begin@1", "owner@1", "commit@1", "commit@2"},
		},
		{
			name: "the old request is acknowledged late",
			hook: func(node *settingsNode) func(sentAdmin) bool {
				var first uint32

				return func(sent sentAdmin) bool {
					switch {
					case adminKind(sent.message) != "owner":
						return false
					case sent.to == 1:
						first = sent.id
						node.renumber()
					default:
						node.status(first, domain.MessageStatusAcked)
					}

					return true
				}
			},
			want: []string{"begin@1", "owner@1", "owner@2", "commit@2"},
		},
		{
			name: "the old request fails",
			hook: func(node *settingsNode) func(sentAdmin) bool {
				return func(sent sentAdmin) bool {
					if adminKind(sent.message) != "commit" || sent.to != 1 {
						return false
					}
					node.renumber()
					node.status(sent.id, domain.MessageStatusFailed)

					return true
				}
			},
			want: []string{"begin@1", "owner@1", "commit@1", "commit@2"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			node.hook = tc.hook(node)

			if err := saveOwnerWithShortTimeout(t, service, mustLocalNodeTarget()); err != nil {
				t.Fatalf("save: %v", err)
			}

			if got := writtenTo(node); !slices.Equal(got, tc.want) {
				t.Fatalf("sent %v, want %v", got, tc.want)
			}
			if got := node.reloadCount(); got != 1 {
				t.Fatalf("reloads %d", got)
			}
			// A read which follows the save, with the target from before it.
			if _, err := service.LoadUserSettings(t.Context(), mustLocalNodeTarget()); err != nil {
				t.Fatalf("load: %v", err)
			}
			if last := node.sent[len(node.sent)-1]; last.to != 2 {
				t.Fatalf("read sent to %d", last.to)
			}
		})
	}
}

func TestSaveDoesNotFollowAnotherConnectionOrNode(t *testing.T) {
	tests := []struct {
		name   string
		target NodeSettingsTarget
		event  func(node *settingsNode)
	}{
		{
			name:   "reconnected",
			target: mustLocalNodeTarget(),
			// What another device says must not be followed, even if it claims the
			// old number.
			event: func(node *settingsNode) {
				node.reconnect()
				node.bus.Publish(bus.TopicLocalNode, busmsg.LocalNodeInfo{NodeNum: 9, PreviousNum: 1})
			},
		},
		{
			name:   "remote target",
			target: NodeSettingsTarget{NodeID: "!00000001"},
			event:  func(node *settingsNode) { node.renumber() },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			node.hook = func(sent sentAdmin) bool {
				if adminKind(sent.message) != "owner" {
					return false
				}
				tc.event(node)
				// So that it all waits in the link at once.
				time.Sleep(5 * time.Millisecond)

				return true
			}

			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if err := service.SaveUserSettings(ctx, tc.target, NodeUserSettings{LongName: "n"}); err == nil {
				t.Fatal("want an error")
			}

			if got, want := writtenTo(node), []string{"begin@1", "owner@1"}; !slices.Equal(got, want) {
				t.Fatalf("sent %v, want %v", got, want)
			}

			// The next save for the same target must not be redirected either.
			node.hook = nil
			node.num = 1
			if err := saveOwnerWithShortTimeout(t, service, tc.target); err != nil {
				t.Fatalf("second save: %v", err)
			}
			if last := node.sent[len(node.sent)-1]; last.to != 1 {
				t.Fatalf("second save sent to %d", last.to)
			}
		})
	}
}

func TestImportProfileFollowsANewNodeNumber(t *testing.T) {
	service, node := newSettingsNode(t)
	node.configs[generated.AdminMessage_LORA_CONFIG] = loraConfigOf(&generated.Config_LoRaConfig{})
	node.hook = func(sent sentAdmin) bool {
		if sent.message.GetSetConfig().GetLora() == nil || sent.to != 1 {
			return false
		}
		node.renumber()

		return true
	}
	ringtone := "beep"
	profile := &generated.DeviceProfile{
		Config:   &generated.LocalConfig{Lora: &generated.Config_LoRaConfig{UsePreset: true}},
		Ringtone: &ringtone,
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := service.ImportProfile(ctx, mustLocalNodeTarget(), profile, NodeProfileImportOptions{}); err != nil {
		t.Fatalf("import: %v", err)
	}

	want := []string{"begin@1", "config@1", "config@2", "other@2", "commit@2"}
	if got := writtenTo(node); !slices.Equal(got, want) {
		t.Fatalf("sent %v, want %v", got, want)
	}
}

func TestChannelSaveFollowsANewNodeNumber(t *testing.T) {
	service, node := newSettingsNode(t)
	node.hook = func(sent sentAdmin) bool {
		if adminKind(sent.message) != "channel" || sent.to != 1 {
			return false
		}
		node.renumber()

		return true
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	err := service.SaveChannelSettings(ctx, mustLocalNodeTarget(), NodeChannelSettingsList{Channels: []NodeChannelSettings{{Name: "A"}}})
	if err != nil {
		t.Fatalf("save: %v", err)
	}

	want := []string{"begin@1", "channel@1", "channel@2", "commit@2"}
	if got := writtenTo(node); !slices.Equal(got, want) {
		t.Fatalf("sent %v, want %v", got, want)
	}
}

// The import dialog keeps the target from when it was opened.
func TestImportProfileWithATargetFromBeforeTheChange(t *testing.T) {
	ringtone := "beep"
	profile := &generated.DeviceProfile{Ringtone: &ringtone}
	target := mustLocalNodeTarget()

	t.Run("same connection", func(t *testing.T) {
		service, node := newSettingsNode(t)
		node.renumber()

		if err := service.ImportProfile(t.Context(), target, profile, NodeProfileImportOptions{}); err != nil {
			t.Fatalf("import: %v", err)
		}
		if got, want := writtenTo(node), []string{"begin@2", "other@2", "commit@2"}; !slices.Equal(got, want) {
			t.Fatalf("sent %v, want %v", got, want)
		}
	})

	t.Run("after a reconnect", func(t *testing.T) {
		service, node := newSettingsNode(t)
		node.renumber()
		node.reconnect()
		node.num = 1

		if err := service.ImportProfile(t.Context(), target, profile, NodeProfileImportOptions{}); err != nil {
			t.Fatalf("import: %v", err)
		}
		if got, want := writtenTo(node), []string{"begin@1", "other@1", "commit@1"}; !slices.Equal(got, want) {
			t.Fatalf("sent %v, want %v", got, want)
		}
	})
}

// The number changes after the operation has started to listen, but its current
// value was read before.
func TestSaveFollowsAChangeWhileItStarts(t *testing.T) {
	service, node := newSettingsNode(t)
	node.onResolve = node.renumber

	if err := saveOwnerWithShortTimeout(t, service, mustLocalNodeTarget()); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got, want := writtenTo(node), []string{"begin@2", "owner@2", "commit@2"}; !slices.Equal(got, want) {
		t.Fatalf("sent %v, want %v", got, want)
	}
}

func eventuallyReloaded(t *testing.T, node *settingsNode) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for node.reloadCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the channels were not requested again")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestChannelsAreRequestedAfterAChangeOutsideASave(t *testing.T) {
	_, node := newSettingsNode(t)

	node.renumber()

	eventuallyReloaded(t, node)
}

// A download would hold up the answers, so it waits for the save to end. A remote
// target doesn't follow the local node, which changes all the same.
func TestChannelsAreRequestedOnlyAfterTheSave(t *testing.T) {
	service, node := newSettingsNode(t)
	during := -1
	node.hook = func(sent sentAdmin) bool {
		switch adminKind(sent.message) {
		case "owner":
			node.renumber()
			node.num = 1
		case "commit":
			time.Sleep(20 * time.Millisecond)
			during = node.reloadCount()
		}

		return false
	}

	if err := saveOwnerWithShortTimeout(t, service, NodeSettingsTarget{NodeID: "!00000001"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if during != 0 {
		t.Fatalf("reloads during the save: %d", during)
	}
	eventuallyReloaded(t, node)
	if got := node.reloadCount(); got != 1 {
		t.Fatalf("reloads %d", got)
	}
}

func TestANumberChangeRequestsTheChannelsOnce(t *testing.T) {
	ringtone := "beep"
	lora := &generated.Config_LoRaConfig{UsePreset: true}
	for name, save := range map[string]func(*NodeSettingsService) error{
		"LoRa": func(s *NodeSettingsService) error {
			return s.SaveLoRaSettings(t.Context(), mustLocalNodeTarget(), NodeLoRaSettings{UsePreset: true})
		},
		"profile": func(s *NodeSettingsService) error {
			profile := &generated.DeviceProfile{Config: &generated.LocalConfig{Lora: lora}, Ringtone: &ringtone}

			return s.ImportProfile(t.Context(), mustLocalNodeTarget(), profile, NodeProfileImportOptions{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			node.configs[generated.AdminMessage_LORA_CONFIG] = &generated.Config{PayloadVariant: &generated.Config_Lora{Lora: lora}}
			node.hook = func(sent sentAdmin) bool {
				if adminKind(sent.message) == "commit" && sent.to == 1 {
					node.renumber()

					return true
				}

				return false
			}

			if err := save(service); err != nil {
				t.Fatalf("save: %v", err)
			}
			time.Sleep(20 * time.Millisecond)
			if got := node.reloadCount(); got != 1 {
				t.Fatalf("reloads %d", got)
			}
		})
	}
}
