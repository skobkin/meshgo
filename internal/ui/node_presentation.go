package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/domain"
)

// nodeDetailedName is the tagged name, with a mark for infrastructure nodes.
func nodeDetailedName(node domain.Node) string {
	base := domain.NodeTaggedName(node)
	if node.IsUnmessageable != nil && *node.IsUnmessageable {
		return base + " {INFRA}"
	}

	return base
}

// nodeNameWithID is the detailed name followed by the ID. A node without a name
// is shown by its ID already, so the ID isn't repeated.
func nodeNameWithID(node domain.Node) string {
	name := nodeDetailedName(node)
	if domain.NodeDisplayName(node) == strings.TrimSpace(node.NodeID) {
		return name
	}

	return fmt.Sprintf("%s (%s)", name, node.NodeID)
}

func formatSeenAgo(lastSeen time.Time, now time.Time) string {
	if lastSeen.IsZero() {
		return "seen: ?"
	}
	d := now.Sub(lastSeen)
	if d < 0 {
		d = 0
	}

	if d < time.Hour {
		minutes := maxRounded(d.Minutes())

		return fmt.Sprintf("%d min", minutes)
	}
	if d < 24*time.Hour {
		hours := maxRounded(d.Hours())
		if hours == 1 {
			return "1 hour"
		}

		return fmt.Sprintf("%d hours", hours)
	}
	days := maxRounded(d.Hours() / 24)
	if days == 1 {
		return "1 day"
	}

	return fmt.Sprintf("%d days", days)
}

func maxRounded(v float64) int {
	n := int(math.Round(v))
	if n < 1 {
		return 1
	}

	return n
}

func isLocalNode(node domain.Node, localNodeID string) bool {
	return nodeLocalityOf(node.NodeID, localNodeID) == nodeLocal
}

func localNodeIDValue(provider func() string) string {
	if provider == nil {
		return ""
	}

	return strings.TrimSpace(provider())
}

func signalLevelLabel(quality domain.SignalQuality) string {
	switch quality {
	case domain.SignalGood:
		return "Good"
	case domain.SignalFair:
		return "Fair"
	case domain.SignalBad:
		return "Bad"
	default:
		return ""
	}
}

const (
	nodeMissingText = "—"
	// Battery levels above 100 mean external power.
	nodeLowBatteryPercent = 20
)

// nodeIdentityView is who a node is, as the list and the overview show it.
type nodeIdentityView struct {
	ShortName, LongName, ID string
	Local, Infra, Favorite  bool
}

func nodeIdentity(node domain.Node, localNodeID string) nodeIdentityView {
	local := isLocalNode(node, localNodeID)

	return nodeIdentityView{
		ShortName: strings.TrimSpace(node.ShortName),
		LongName:  strings.TrimSpace(node.LongName),
		ID:        strings.TrimSpace(node.NodeID),
		Local:     local,
		Infra:     node.IsUnmessageable != nil && *node.IsUnmessageable,
		Favorite:  !local && node.IsFavorite != nil && *node.IsFavorite,
	}
}

// title is the long name, else the short name, else the ID.
func (v nodeIdentityView) title() string {
	return domain.NodeDisplayName(domain.Node{NodeID: v.ID, ShortName: v.ShortName, LongName: v.LongName})
}

// subtitle is the ID below a name, and empty when the title is the ID.
func (v nodeIdentityView) subtitle() string {
	if v.LongName == "" && v.ShortName == "" {
		return ""
	}

	return v.ID
}

// nodeEnumText makes a protocol enum name readable.
func nodeEnumText(raw string) string {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "_", " "))
	if text == "" {
		return nodeMissingText
	}

	return text
}

type nodePowerKind int

const (
	nodePowerUnknown nodePowerKind = iota
	nodePowerPercent
	nodePowerExternal
)

type nodePowerView struct {
	Kind nodePowerKind
	// Percent and Low are set for nodePowerPercent only.
	Percent uint32
	Low     bool
}

func nodePower(batteryLevel *uint32) nodePowerView {
	switch {
	case batteryLevel == nil:
		return nodePowerView{}
	case *batteryLevel > 100:
		return nodePowerView{Kind: nodePowerExternal}
	default:
		return nodePowerView{
			Kind:    nodePowerPercent,
			Percent: *batteryLevel,
			Low:     *batteryLevel <= nodeLowBatteryPercent,
		}
	}
}

// short is the text for the list.
func (v nodePowerView) short() string {
	switch v.Kind {
	case nodePowerPercent:
		return fmt.Sprintf("%d%%", v.Percent)
	case nodePowerExternal:
		return "Ext."
	default:
		return nodeMissingText
	}
}

// long is the text for details.
func (v nodePowerView) long() string {
	if v.Kind == nodePowerExternal {
		return "External"
	}

	return v.short()
}

// nodeSignalReading is a node's signal. A missing metric has empty text and
// color; the rating needs both metrics.
type nodeSignalReading struct {
	Quality domain.SignalQuality
	Label   string
	Color   fyne.ThemeColorName

	RSSI, SNR           string
	RSSIColor, SNRColor fyne.ThemeColorName
}

func nodeSignal(rssi *int, snr *float64) nodeSignalReading {
	// The classifier takes an RSSI of zero as not measured.
	if rssi != nil && *rssi == 0 {
		rssi = nil
	}
	var out nodeSignalReading
	if quality, ok := signalQualityFromMetrics(rssi, snr); ok {
		out.Quality = quality
		out.Label = signalLevelLabel(quality)
		out.Color = nodeSignalColorName(signalThemeColorForQuality(quality))
	}
	if rssi != nil {
		out.RSSI = fmt.Sprintf("%d dBm", *rssi)
		out.RSSIColor = nodeSignalColorName(signalThemeColorForRSSI(*rssi))
	}
	if snr != nil {
		out.SNR = fmt.Sprintf("%.2f dB", *snr)
		out.SNRColor = nodeSignalColorName(signalThemeColorForSNR(*snr))
	}

	return out
}

// raw is the measured values, such as "-112 dBm · -10.75 dB".
func (r nodeSignalReading) raw() string {
	if r.RSSI != "" && r.SNR != "" {
		return r.RSSI + " · " + r.SNR
	}

	return r.RSSI + r.SNR
}

func nodeAgeText(lastHeard, now time.Time) string {
	if lastHeard.IsZero() {
		return nodeMissingText
	}

	return formatSeenAgo(lastHeard, now)
}

// distanceLabel is a length in m or km. The limits are where the shorter form
// would round up to the next one.
func distanceLabel(meters float64) string {
	switch {
	case meters <= 0:
		return "0 m"
	case meters < 999.5:
		return fmt.Sprintf("%.0f m", meters)
	case meters < 9950:
		return fmt.Sprintf("%.1f km", meters/1000)
	default:
		return fmt.Sprintf("%.0f km", meters/1000)
	}
}
