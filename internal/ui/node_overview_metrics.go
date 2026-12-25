package ui

import (
	"fmt"
	"math"
	"time"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/domain"
)

// overviewField is one labelled value. A missing color means plain text.
type overviewField struct {
	Label, Value string
	Color        fyne.ThemeColorName
	// Battery is set for a battery level, which gets an icon.
	Battery nodePowerView
}

// overviewSummary is the card on top.
type overviewSummary struct {
	Fields   []overviewField
	Promoted bool
}

func overviewSummaryOf(node domain.Node, local bool, now time.Time) overviewSummary {
	signal := nodeSignal(node.RSSI, node.SNR)
	uptime := nodeMissingText
	if node.UptimeSeconds != nil {
		uptime = overviewUptime(node.UptimeSeconds)
	}
	out := overviewSummary{Fields: []overviewField{
		{Label: "Last heard", Value: nodeAgeText(node.LastHeardAt, now)},
		{Label: "Uptime", Value: uptime},
	}}
	// Our own radio has no signal from itself, so power is more useful.
	if local && signal.RSSI == "" && signal.SNR == "" {
		out.Promoted = node.BatteryLevel != nil || node.Voltage != nil
		out.Fields = append(out.Fields,
			overviewBatteryField(node.BatteryLevel),
			overviewField{Label: "Voltage", Value: overviewVolts(node.Voltage)},
		)

		return out
	}
	out.Fields = append(out.Fields,
		overviewSignalField("RSSI", signal.RSSI, signal.RSSIColor),
		overviewSignalField("SNR", signal.SNR, signal.SNRColor),
	)

	return out
}

func overviewSignalField(label, value string, color fyne.ThemeColorName) overviewField {
	if value == "" {
		return overviewField{Label: label, Value: nodeMissingText}
	}

	return overviewField{Label: label, Value: value, Color: color}
}

func overviewBatteryField(level *uint32) overviewField {
	power := nodePower(level)
	field := overviewField{Label: "Battery", Value: power.long(), Battery: power}
	if power.Low {
		field.Color = nodeColorBad
	}

	return field
}

func overviewVolts(voltage *float64) string {
	if voltage == nil {
		return nodeMissingText
	}

	return fmt.Sprintf("%.2f V", *voltage)
}

func overviewUptime(uptimeSeconds *uint32) string {
	if uptimeSeconds == nil {
		return "unknown"
	}
	d := time.Duration(*uptimeSeconds) * time.Second
	if d < time.Minute {
		return d.String()
	}
	days := d / (24 * time.Hour)
	d -= days * 24 * time.Hour
	hours := d / time.Hour
	d -= hours * time.Hour
	minutes := d / time.Minute
	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hours, minutes)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}

	return fmt.Sprintf("%dm", minutes)
}

// overviewPowerFields leaves battery and voltage out when the summary shows them.
func overviewPowerFields(node domain.Node, promoted bool) []overviewField {
	var fields []overviewField
	if node.BatteryLevel != nil && !promoted {
		fields = append(fields, overviewBatteryField(node.BatteryLevel))
	}
	if node.Voltage != nil && !promoted {
		fields = append(fields, overviewField{Label: "Voltage", Value: overviewVolts(node.Voltage)})
	}
	if node.PowerVoltage != nil {
		fields = append(fields, overviewField{Label: "Power voltage", Value: overviewVolts(node.PowerVoltage)})
	}
	if node.PowerCurrent != nil {
		fields = append(fields, overviewField{Label: "Power current", Value: fmt.Sprintf("%.3f A", *node.PowerCurrent)})
	}

	return fields
}

func overviewRadioFields(node domain.Node) []overviewField {
	var fields []overviewField
	if node.ChannelUtilization != nil {
		fields = append(fields, overviewField{Label: "Channel utilization", Value: fmt.Sprintf("%.2f%%", *node.ChannelUtilization)})
	}
	if node.AirUtilTx != nil {
		fields = append(fields, overviewField{Label: "TX air utilization", Value: fmt.Sprintf("%.2f%%", *node.AirUtilTx)})
	}

	return fields
}

// overviewPositionFields is empty unless both coordinates are known.
func overviewPositionFields(node domain.Node, now time.Time) []overviewField {
	if node.Latitude == nil || node.Longitude == nil {
		return nil
	}
	fields := []overviewField{
		{Label: "Latitude", Value: fmt.Sprintf("%.6f", *node.Latitude)},
		{Label: "Longitude", Value: fmt.Sprintf("%.6f", *node.Longitude)},
	}
	if node.Altitude != nil {
		fields = append(fields, overviewField{Label: "Altitude", Value: fmt.Sprintf("%d m", *node.Altitude)})
	}
	if node.PositionPrecisionBits != nil {
		fields = append(fields, overviewField{Label: "Precision", Value: nodeChannelPositionPrecisionLabel(*node.PositionPrecisionBits)})
	}
	updated := node.PositionUpdatedAt
	if updated.IsZero() {
		updated = node.LastHeardAt
	}

	return append(fields, overviewField{Label: "Position age", Value: nodeAgeText(updated, now)})
}

func overviewEnvironmentFields(node domain.Node) []overviewField {
	var fields []overviewField
	add := func(label, format string, value *float64) {
		if value != nil {
			fields = append(fields, overviewField{Label: label, Value: fmt.Sprintf(format, *value)})
		}
	}
	add("Temperature", "%.1f °C", node.Temperature)
	add("Humidity", "%.1f%%", node.Humidity)
	add("Pressure", "%.1f hPa", node.Pressure)
	add("Soil temperature", "%.1f °C", node.SoilTemperature)
	if node.SoilMoisture != nil {
		fields = append(fields, overviewField{Label: "Soil moisture", Value: fmt.Sprintf("%d%%", *node.SoilMoisture)})
	}
	if dewPoint, ok := calculateDewPointCelsius(node.Temperature, node.Humidity); ok {
		add("Dew point", "%.1f °C", &dewPoint)
	}
	add("Gas resistance", "%.2f MΩ", node.GasResistance)
	add("Light", "%.1f lx", node.Lux)
	add("UV light", "%.1f UVlx", node.UVLux)
	add("Radiation", "%.2f μR/h", node.Radiation)

	return fields
}

func overviewAirQualityFields(node domain.Node) []overviewField {
	if node.AirQualityIndex == nil {
		return nil
	}

	return []overviewField{{Label: "Air quality index", Value: fmt.Sprintf("%.1f", *node.AirQualityIndex)}}
}

func calculateDewPointCelsius(temperature, humidity *float64) (float64, bool) {
	if temperature == nil || humidity == nil || *humidity <= 0 {
		return 0, false
	}
	const (
		a = 17.27
		b = 237.7
	)
	alpha := (a * *temperature / (b + *temperature)) + math.Log(*humidity/100.0)
	if math.IsNaN(alpha) || math.IsInf(alpha, 0) {
		return 0, false
	}
	dewPoint := (b * alpha) / (a - alpha)
	if math.IsNaN(dewPoint) || math.IsInf(dewPoint, 0) {
		return 0, false
	}

	return dewPoint, true
}
