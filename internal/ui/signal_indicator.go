package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
)

func signalQualityFromMetrics(rssi *int, snr *float64) (domain.SignalQuality, bool) {
	if rssi == nil || snr == nil {
		return domain.SignalUnknown, false
	}
	quality := domain.DetermineSignalQuality(float32(*snr), *rssi)
	if quality == domain.SignalUnknown {
		return quality, false
	}

	return quality, true
}

func signalBarsForQuality(quality domain.SignalQuality) string {
	switch quality {
	case domain.SignalGood:
		return "▂▅█"
	case domain.SignalFair:
		return "▂▅ "
	case domain.SignalBad:
		return "▂  "
	default:
		return ""
	}
}

func signalThemeColorForQuality(quality domain.SignalQuality) fyne.ThemeColorName {
	switch quality {
	case domain.SignalGood:
		return theme.ColorNameSuccess
	case domain.SignalFair:
		return theme.ColorNameWarning
	case domain.SignalBad:
		return theme.ColorNameError
	default:
		return theme.ColorNameForeground
	}
}

func signalThemeColorForRSSI(rssi int) fyne.ThemeColorName {
	switch {
	case rssi >= domain.RSSIGood:
		return theme.ColorNameSuccess
	case rssi >= domain.RSSIFair:
		return theme.ColorNameWarning
	default:
		return theme.ColorNameError
	}
}

func signalThemeColorForSNR(snr float64) fyne.ThemeColorName {
	switch {
	case snr >= float64(domain.SNRGood):
		return theme.ColorNameSuccess
	case snr >= float64(domain.SNRFair):
		return theme.ColorNameWarning
	default:
		return theme.ColorNameError
	}
}
