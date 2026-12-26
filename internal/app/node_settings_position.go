package app

import (
	"context"
	"fmt"
	"math"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadPositionSettings(ctx context.Context, target NodeSettingsTarget) (NodePositionSettings, error) {
	cfg, err := s.loadConfig(ctx, target, generated.AdminMessage_POSITION_CONFIG, "get_config.position")
	if err != nil {
		return NodePositionSettings{}, err
	}
	position := cfg.GetPosition()
	if position == nil {
		return NodePositionSettings{}, fmt.Errorf("position config payload is empty")
	}

	return NodePositionSettings{
		NodeID:                            strings.TrimSpace(target.NodeID),
		PositionBroadcastSecs:             position.GetPositionBroadcastSecs(),
		PositionBroadcastSmartEnabled:     position.GetPositionBroadcastSmartEnabled(),
		FixedPosition:                     position.GetFixedPosition(),
		GpsUpdateInterval:                 position.GetGpsUpdateInterval(),
		PositionFlags:                     position.GetPositionFlags(),
		RxGPIO:                            position.GetRxGpio(),
		TxGPIO:                            position.GetTxGpio(),
		BroadcastSmartMinimumDistance:     position.GetBroadcastSmartMinimumDistance(),
		BroadcastSmartMinimumIntervalSecs: position.GetBroadcastSmartMinimumIntervalSecs(),
		GpsEnGPIO:                         position.GetGpsEnGpio(),
		GpsMode:                           int32(position.GetGpsMode()),
	}, nil
}

func (s *NodeSettingsService) SavePositionSettings(ctx context.Context, target NodeSettingsTarget, settings NodePositionSettings) error {
	var (
		fixed  *generated.Position
		config *generated.AdminMessage
	)

	return s.editSettings(ctx, target, "set_config.position", nodeSettingsOpTimeout,
		func(readCtx context.Context, node *nodeLink) (err error) {
			if settings.FixedPosition {
				if fixed, err = fixedPosition(settings); err != nil {
					return err
				}
			}
			config, err = configUpdate(readCtx, s, node, "set_config.position", generated.AdminMessage_POSITION_CONFIG,
				(*generated.Config).GetPosition, func(position *generated.Config_PositionConfig) {
					position.PositionBroadcastSecs = settings.PositionBroadcastSecs
					position.PositionBroadcastSmartEnabled = settings.PositionBroadcastSmartEnabled
					position.FixedPosition = settings.FixedPosition
					position.GpsUpdateInterval = settings.GpsUpdateInterval
					position.PositionFlags = settings.PositionFlags
					position.RxGpio = settings.RxGPIO
					position.TxGpio = settings.TxGPIO
					position.BroadcastSmartMinimumDistance = settings.BroadcastSmartMinimumDistance
					position.BroadcastSmartMinimumIntervalSecs = settings.BroadcastSmartMinimumIntervalSecs
					position.GpsEnGpio = settings.GpsEnGPIO
					position.GpsMode = generated.Config_PositionConfig_GpsMode(settings.GpsMode)
				})

			return err
		},
		func(saveCtx context.Context, node *nodeLink) error {
			if fixed != nil {
				if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_fixed_position", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetFixedPosition{SetFixedPosition: fixed},
				}); err != nil {
					return fmt.Errorf("set fixed position: %w", err)
				}
			} else if settings.RemoveFixedPosition {
				if err := s.sendAdminAndWaitStatus(saveCtx, node, "remove_fixed_position", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_RemoveFixedPosition{RemoveFixedPosition: true},
				}); err != nil {
					return fmt.Errorf("remove fixed position: %w", err)
				}
			}
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_config.position", config); err != nil {
				return fmt.Errorf("set position config: %w", err)
			}

			return nil
		},
	)
}

func fixedPosition(settings NodePositionSettings) (*generated.Position, error) {
	if settings.FixedLatitude == nil || settings.FixedLongitude == nil {
		return nil, fmt.Errorf("fixed position requires latitude and longitude")
	}
	latI, lonI, err := encodeFixedPositionCoordinates(*settings.FixedLatitude, *settings.FixedLongitude)
	if err != nil {
		return nil, err
	}
	altitude := int32(0)
	if settings.FixedAltitude != nil {
		altitude = *settings.FixedAltitude
	}

	return &generated.Position{LatitudeI: &latI, LongitudeI: &lonI, Altitude: &altitude}, nil
}

func encodeFixedPositionCoordinates(latitude, longitude float64) (int32, int32, error) {
	if math.IsNaN(latitude) || math.IsInf(latitude, 0) || latitude < -90 || latitude > 90 {
		return 0, 0, fmt.Errorf("fixed position latitude must be between -90 and 90")
	}
	if math.IsNaN(longitude) || math.IsInf(longitude, 0) || longitude < -180 || longitude > 180 {
		return 0, 0, fmt.Errorf("fixed position longitude must be between -180 and 180")
	}

	lat := int32(math.Round(latitude * 1e7))
	lon := int32(math.Round(longitude * 1e7))

	return lat, lon, nil
}
