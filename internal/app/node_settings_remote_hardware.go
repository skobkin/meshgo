package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadRemoteHardwareSettings(ctx context.Context, target NodeSettingsTarget) (NodeRemoteHardwareSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_REMOTEHARDWARE_CONFIG, "get_module_config.remote_hardware")
	if err != nil {
		return NodeRemoteHardwareSettings{}, err
	}
	hardware := cfg.GetRemoteHardware()
	if hardware == nil {
		return NodeRemoteHardwareSettings{}, fmt.Errorf("remote hardware module config payload is empty")
	}

	return NodeRemoteHardwareSettings{
		NodeID:                  strings.TrimSpace(target.NodeID),
		Enabled:                 hardware.GetEnabled(),
		AllowUndefinedPinAccess: hardware.GetAllowUndefinedPinAccess(),
		AvailablePins: func() []uint32 {
			pins := hardware.GetAvailablePins()
			out := make([]uint32, 0, len(pins))
			for _, pin := range pins {
				if pin == nil {
					continue
				}
				out = append(out, pin.GetGpioPin())
			}

			return out
		}(),
	}, nil
}

func (s *NodeSettingsService) SaveRemoteHardwareSettings(ctx context.Context, target NodeSettingsTarget, settings NodeRemoteHardwareSettings) error {
	return updateModuleConfig(ctx, s, target, "set_module_config.remote_hardware", generated.AdminMessage_REMOTEHARDWARE_CONFIG,
		(*generated.ModuleConfig).GetRemoteHardware, func(hardware *generated.ModuleConfig_RemoteHardwareConfig) {
			hardware.Enabled = settings.Enabled
			hardware.AllowUndefinedPinAccess = settings.AllowUndefinedPinAccess
			hardware.AvailablePins = remoteHardwarePins(hardware.GetAvailablePins(), settings.AvailablePins)
		})
}

// remoteHardwarePins keeps the name and type, which MeshGo doesn't show, of the
// pins whose GPIO stays in the list.
func remoteHardwarePins(current []*generated.RemoteHardwarePin, gpios []uint32) []*generated.RemoteHardwarePin {
	remaining := slices.Clone(current)
	pins := make([]*generated.RemoteHardwarePin, 0, len(gpios))
	for _, gpio := range gpios {
		index := slices.IndexFunc(remaining, func(pin *generated.RemoteHardwarePin) bool {
			return pin != nil && pin.GetGpioPin() == gpio
		})
		if index < 0 {
			pins = append(pins, &generated.RemoteHardwarePin{GpioPin: gpio})

			continue
		}
		pins = append(pins, remaining[index])
		remaining = slices.Delete(remaining, index, index+1)
	}

	return pins
}
