package config

import "slices"

// ApplicationIcon identifies the artwork of the application icon.
type ApplicationIcon string

const (
	ApplicationIconReceiver ApplicationIcon = "receiver"
	ApplicationIconAntenna  ApplicationIcon = "antenna"
	ApplicationIconWave     ApplicationIcon = "wave"
	ApplicationIconCell     ApplicationIcon = "cell"
	ApplicationIconSignal   ApplicationIcon = "signal"

	DefaultApplicationIcon = ApplicationIconReceiver
)

// ApplicationIconInfo describes a selectable application icon.
type ApplicationIconInfo struct {
	ID   ApplicationIcon
	Name string
}

// The only list of the icons, in the order they are shown. Each one needs its
// artwork in internal/resources/ui/app_icons/<ID>.
var applicationIcons = []ApplicationIconInfo{
	{ID: ApplicationIconReceiver, Name: "Receiver"},
	{ID: ApplicationIconAntenna, Name: "Antenna"},
	{ID: ApplicationIconWave, Name: "Wave"},
	{ID: ApplicationIconCell, Name: "Cell"},
	{ID: ApplicationIconSignal, Name: "Signal"},
}

// ApplicationIcons returns the selectable icons in display order.
func ApplicationIcons() []ApplicationIconInfo {
	return slices.Clone(applicationIcons)
}

// NormalizeApplicationIcon replaces an empty or unknown value with the default.
func NormalizeApplicationIcon(icon ApplicationIcon) ApplicationIcon {
	for _, known := range applicationIcons {
		if known.ID == icon {
			return icon
		}
	}

	return DefaultApplicationIcon
}
