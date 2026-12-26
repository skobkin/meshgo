package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadDisplaySettings(ctx context.Context, target NodeSettingsTarget) (NodeDisplaySettings, error) {
	cfg, err := s.loadConfig(ctx, target, generated.AdminMessage_DISPLAY_CONFIG, "get_config.display")
	if err != nil {
		return NodeDisplaySettings{}, err
	}
	display := cfg.GetDisplay()
	if display == nil {
		return NodeDisplaySettings{}, fmt.Errorf("display config payload is empty")
	}
	//nolint:staticcheck // Kept for Android parity while this proto field remains present upstream.
	compassNorthTop := display.GetCompassNorthTop()

	return NodeDisplaySettings{
		NodeID:                 strings.TrimSpace(target.NodeID),
		ScreenOnSecs:           display.GetScreenOnSecs(),
		AutoScreenCarouselSecs: display.GetAutoScreenCarouselSecs(),
		CompassNorthTop:        compassNorthTop,
		FlipScreen:             display.GetFlipScreen(),
		Units:                  int32(display.GetUnits()),
		Oled:                   int32(display.GetOled()),
		DisplayMode:            int32(display.GetDisplaymode()),
		HeadingBold:            display.GetHeadingBold(),
		WakeOnTapOrMotion:      display.GetWakeOnTapOrMotion(),
		CompassOrientation:     int32(display.GetCompassOrientation()),
		Use12HClock:            display.GetUse_12HClock(),
		UseLongNodeName:        display.GetUseLongNodeName(),
		EnableMessageBubbles:   display.GetEnableMessageBubbles(),
	}, nil
}

func (s *NodeSettingsService) SaveDisplaySettings(ctx context.Context, target NodeSettingsTarget, settings NodeDisplaySettings) error {
	return updateConfig(ctx, s, target, "set_config.display", generated.AdminMessage_DISPLAY_CONFIG,
		(*generated.Config).GetDisplay, func(display *generated.Config_DisplayConfig) {
			display.ScreenOnSecs = settings.ScreenOnSecs
			display.AutoScreenCarouselSecs = settings.AutoScreenCarouselSecs
			display.CompassNorthTop = settings.CompassNorthTop //nolint:staticcheck // Kept for Android parity while this proto field remains present upstream.
			display.FlipScreen = settings.FlipScreen
			display.Units = generated.Config_DisplayConfig_DisplayUnits(settings.Units)
			display.Oled = generated.Config_DisplayConfig_OledType(settings.Oled)
			display.Displaymode = generated.Config_DisplayConfig_DisplayMode(settings.DisplayMode)
			display.HeadingBold = settings.HeadingBold
			display.WakeOnTapOrMotion = settings.WakeOnTapOrMotion
			display.CompassOrientation = generated.Config_DisplayConfig_CompassOrientation(settings.CompassOrientation)
			display.Use_12HClock = settings.Use12HClock
			display.UseLongNodeName = settings.UseLongNodeName
			display.EnableMessageBubbles = settings.EnableMessageBubbles
		})
}
