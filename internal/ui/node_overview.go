package ui

import (
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/resources"
)

type nodeOverviewOptions struct {
	Title              string
	NodeStore          *domain.NodeStore
	Bus                bus.MessageBus
	NodeID             func() string
	OnDirectMessage    func(domain.Node)
	OnTraceroute       func(domain.Node)
	OnNodeSettings     func()
	OnRequestUserInfo  func(domain.Node)
	OnRequestTelemetry func(domain.Node, radio.TelemetryRequestKind)
	OnTelemetryLog     func(domain.Node)
	OnPositionLog      func(domain.Node)
	OnIdentityLog      func(domain.Node)
	PositionMapURL     func(domain.Node) *url.URL
	ShowCloseButton    bool
	OnClose            func()
	ShowActions        bool
	ModeLocalNode      bool
	// Allowed is asked on every render; nil allows everything.
	Allowed func(NodeAction) bool
}

type overviewMetric struct {
	Label     string
	Value     string
	ColorName fyne.ThemeColorName
}

func newNodeOverviewContent(opts nodeOverviewOptions) (fyne.CanvasObject, func()) {
	title := widget.NewLabelWithStyle(orUnknown(opts.Title), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	closeButton := widget.NewButton("X", func() {
		if opts.OnClose != nil {
			opts.OnClose()
		}
	})
	if !opts.ShowCloseButton {
		closeButton.Hide()
	}
	header := container.NewHBox(title, layout.NewSpacer(), closeButton)

	identityTables := container.NewVBox()
	publicKeyEntry := widget.NewEntry()
	publicKeyEntry.Disable()
	publicKeyCopyButton := widget.NewButton("Copy", func() {
		if err := copyTextToClipboard(publicKeyEntry.Text); err != nil {
			nodeSettingsTabLogger.Debug("copy public key from overview failed", "error", err)
		}
	})
	publicKeyCopyButton.Disable()
	identity := container.NewVBox(
		identityTables,
		widget.NewForm(widget.NewFormItem(
			"Public key",
			container.NewBorder(nil, nil, nil, publicKeyCopyButton, publicKeyEntry),
		)),
	)

	powerSection := container.NewVBox()
	environmentSection := container.NewVBox()
	airQualitySection := container.NewVBox()
	otherSection := container.NewVBox()
	positionSection := container.NewVBox()
	firmwareSection := container.NewVBox()

	var requestIdentityButton *widget.Button
	var requestPowerButton *widget.Button
	var requestEnvironmentButton *widget.Button
	var requestAirQualityButton *widget.Button
	var requestOtherButton *widget.Button
	if !opts.ModeLocalNode {
		requestIdentityButton = widget.NewButtonWithIcon("", overviewRefreshIconResource(), nil)
		requestPowerButton = widget.NewButtonWithIcon("", overviewRefreshIconResource(), nil)
		requestEnvironmentButton = widget.NewButtonWithIcon("", overviewRefreshIconResource(), nil)
		requestAirQualityButton = widget.NewButtonWithIcon("", overviewRefreshIconResource(), nil)
		requestOtherButton = widget.NewButtonWithIcon("", overviewRefreshIconResource(), nil)
		requestIdentityButton.Disable()
		requestPowerButton.Disable()
		requestEnvironmentButton.Disable()
		requestAirQualityButton.Disable()
		requestOtherButton.Disable()
	}

	identityCardActions := make([]fyne.CanvasObject, 0, 1)
	if requestIdentityButton != nil {
		identityCardActions = append(identityCardActions, requestIdentityButton)
	}
	powerCardActions := make([]fyne.CanvasObject, 0, 1)
	if requestPowerButton != nil {
		powerCardActions = append(powerCardActions, requestPowerButton)
	}
	environmentCardActions := make([]fyne.CanvasObject, 0, 1)
	if requestEnvironmentButton != nil {
		environmentCardActions = append(environmentCardActions, requestEnvironmentButton)
	}
	airQualityCardActions := make([]fyne.CanvasObject, 0, 1)
	if requestAirQualityButton != nil {
		airQualityCardActions = append(airQualityCardActions, requestAirQualityButton)
	}
	otherCardActions := make([]fyne.CanvasObject, 0, 1)
	if requestOtherButton != nil {
		otherCardActions = append(otherCardActions, requestOtherButton)
	}

	identityCard := overviewCard("Identity", identity, identityCardActions...)
	powerCard := overviewCard("Telemetry: Power", powerSection, powerCardActions...)
	environmentCard := overviewCard("Telemetry: Environmental", environmentSection, environmentCardActions...)
	airQualityCard := overviewCard("Telemetry: Air Quality", airQualitySection, airQualityCardActions...)
	otherCard := overviewCard("Telemetry: Other", otherSection, otherCardActions...)
	positionCardTitle := container.NewStack(overviewCardTitleLabel("Position"))
	positionCard := overviewCardWithTitle(positionCardTitle, positionSection)
	firmwareCard := overviewCard("Firmware and Board", firmwareSection)

	adminButton := widget.NewButton("Administration", nil)
	adminButton.Disable()
	adminCard := overviewCard("Remote Administration", container.NewVBox(
		widget.NewLabel("Remote administration is not implemented yet."),
		adminButton,
	))

	chatButton := widget.NewButton("Chat", nil)
	tracerouteButton := widget.NewButton("Traceroute", nil)
	telemetryLogButton := widget.NewButton("Telemetry log", nil)
	positionLogButton := widget.NewButton("Position log", nil)
	identityLogButton := widget.NewButton("Identity log", nil)
	tracerouteLogButton := widget.NewButton("Traceroute log", nil)
	telemetryLogButton.Disable()
	positionLogButton.Disable()
	identityLogButton.Disable()
	tracerouteLogButton.Disable()

	actionsContent := container.NewVBox(
		container.NewGridWithColumns(2, chatButton, tracerouteButton),
		container.NewGridWithColumns(4, telemetryLogButton, positionLogButton, identityLogButton, tracerouteLogButton),
	)
	// Offered for the local node only, so it takes no place for the others.
	settingsButton := widget.NewButton("Node settings", opts.OnNodeSettings)
	settingsButton.Hide()
	actionsContent.Add(settingsButton)
	actionsCard := overviewCard("Actions", actionsContent)
	if !opts.ShowActions {
		actionsCard.Hide()
	}

	body := container.NewVBox(
		identityCard,
		powerCard,
		environmentCard,
		airQualityCard,
		otherCard,
		positionCard,
		adminCard,
		firmwareCard,
		actionsCard,
	)
	setBodyCards := func(cards []fyne.CanvasObject) {
		body.Objects = cards
		body.Refresh()
	}
	scroll := container.NewVScroll(body)
	scroll.SetMinSize(fyne.NewSize(700, 520))
	content := container.NewBorder(
		container.NewVBox(
			header,
			widget.NewSeparator(),
		),
		nil,
		nil,
		nil,
		scroll,
	)

	resolveNode := func() (domain.Node, bool) {
		if opts.NodeID == nil || opts.NodeStore == nil {
			return domain.Node{}, false
		}
		nodeID := strings.TrimSpace(opts.NodeID())
		if nodeID == "" {
			return domain.Node{}, false
		}

		return opts.NodeStore.Get(nodeID)
	}

	allowed := func(action NodeAction) bool {
		return opts.Allowed == nil || opts.Allowed(action)
	}

	render := func() {
		node, ok := resolveNode()
		if !ok {
			setOverviewSectionMetricRows(identityTables, [][]overviewMetric{
				{
					{Label: "Node", Value: "information is unavailable"},
				},
				{
					{Label: "Last heard", Value: "unknown"},
					{Label: "RSSI", Value: "unknown"},
					{Label: "SNR", Value: "unknown"},
				},
			})
			publicKeyEntry.SetText("")
			publicKeyCopyButton.Disable()
			if requestIdentityButton != nil {
				requestIdentityButton.Disable()
			}
			if requestPowerButton != nil {
				requestPowerButton.Disable()
			}
			if requestEnvironmentButton != nil {
				requestEnvironmentButton.Disable()
			}
			if requestAirQualityButton != nil {
				requestAirQualityButton.Disable()
			}
			if requestOtherButton != nil {
				requestOtherButton.Disable()
			}
			setOverviewSectionMetricRows(firmwareSection, [][]overviewMetric{{
				{Label: "Firmware", Value: "unknown"},
				{Label: "Board", Value: "unknown"},
				{Label: "Image", Value: "unavailable (placeholder)"},
			}})
			chatButton.Disable()
			tracerouteButton.Disable()
			telemetryLogButton.Disable()
			positionLogButton.Disable()
			identityLogButton.Disable()
			settingsButton.Hide()
			setBodyCards([]fyne.CanvasObject{
				identityCard,
				adminCard,
				firmwareCard,
				actionsCard,
			})

			return
		}

		identityMetrics := []overviewMetric{
			{Label: "ID", Value: orUnknown(node.NodeID)},
			{Label: "Short name", Value: orUnknown(node.ShortName)},
			{Label: "Long name", Value: orUnknown(node.LongName)},
		}
		if uptime := overviewUptime(node.UptimeSeconds); uptime != "unknown" {
			identityMetrics = append(identityMetrics, overviewMetric{Label: "Uptime", Value: uptime})
		}
		setOverviewSectionMetricRows(identityTables, [][]overviewMetric{
			identityMetrics,
			{
				{Label: "Last heard", Value: overviewAgo(node.LastHeardAt)},
				overviewRSSIMetric(node),
				overviewSNRMetric(node),
			},
		})
		publicKeyEntry.SetText(encodeNodeSettingsKeyBase64(node.PublicKey))
		if strings.TrimSpace(publicKeyEntry.Text) == "" {
			publicKeyCopyButton.Disable()
		} else {
			publicKeyCopyButton.Enable()
		}

		if opts.OnDirectMessage != nil && !opts.ModeLocalNode && allowed(NodeActionDirectMessage) {
			chatButton.Enable()
			chatButton.OnTapped = func() { opts.OnDirectMessage(node) }
		} else {
			chatButton.Disable()
		}
		if opts.OnNodeSettings != nil && allowed(NodeActionSettings) {
			settingsButton.Show()
		} else {
			settingsButton.Hide()
		}
		if opts.OnTraceroute != nil && !opts.ModeLocalNode && allowed(NodeActionTraceroute) {
			tracerouteButton.Enable()
			tracerouteButton.OnTapped = func() { opts.OnTraceroute(node) }
		} else {
			tracerouteButton.Disable()
		}
		if opts.OnTelemetryLog != nil && allowed(NodeActionTelemetryLog) {
			telemetryLogButton.Enable()
			telemetryLogButton.OnTapped = func() { opts.OnTelemetryLog(node) }
		} else {
			telemetryLogButton.Disable()
		}
		if opts.OnPositionLog != nil && allowed(NodeActionPositionLog) {
			positionLogButton.Enable()
			positionLogButton.OnTapped = func() { opts.OnPositionLog(node) }
		} else {
			positionLogButton.Disable()
		}
		if opts.OnIdentityLog != nil && allowed(NodeActionIdentityLog) {
			identityLogButton.Enable()
			identityLogButton.OnTapped = func() { opts.OnIdentityLog(node) }
		} else {
			identityLogButton.Disable()
		}
		if requestIdentityButton != nil && opts.OnRequestUserInfo != nil && allowed(NodeActionRequestUserInfo) {
			requestIdentityButton.Enable()
			requestIdentityButton.OnTapped = func() { opts.OnRequestUserInfo(node) }
		} else if requestIdentityButton != nil {
			requestIdentityButton.Disable()
		}
		for _, request := range []struct {
			button *widget.Button
			action NodeAction
			kind   radio.TelemetryRequestKind
		}{
			{requestPowerButton, NodeActionRequestPower, radio.TelemetryRequestPower},
			{requestEnvironmentButton, NodeActionRequestEnvironment, radio.TelemetryRequestEnvironment},
			{requestAirQualityButton, NodeActionRequestAirQuality, radio.TelemetryRequestAirQuality},
			{requestOtherButton, NodeActionRequestDeviceMetrics, radio.TelemetryRequestDevice},
		} {
			switch {
			case request.button == nil:
			case opts.OnRequestTelemetry != nil && allowed(request.action):
				request.button.Enable()
				request.button.OnTapped = func() { opts.OnRequestTelemetry(node, request.kind) }
			default:
				request.button.Disable()
			}
		}

		powerMetrics := overviewPowerTelemetryMetrics(node)
		if len(powerMetrics) > 0 {
			setOverviewSectionMetrics(powerSection, powerMetrics)
		}

		envMetrics := overviewEnvironmentTelemetryMetrics(node)
		if len(envMetrics) > 0 {
			setOverviewSectionMetrics(environmentSection, envMetrics)
		}
		airQualityMetrics := overviewAirQualityTelemetryMetrics(node)
		if len(airQualityMetrics) > 0 {
			setOverviewSectionMetrics(airQualitySection, airQualityMetrics)
		}

		otherMetrics := overviewOtherTelemetryMetrics(node)
		if len(otherMetrics) > 0 {
			setOverviewSectionMetrics(otherSection, otherMetrics)
		}

		positionURL := (*url.URL)(nil)
		if opts.PositionMapURL != nil {
			positionURL = opts.PositionMapURL(node)
		}
		positionMetrics := overviewPositionMetrics(node)
		if positionURL != nil {
			positionCardTitle.Objects = []fyne.CanvasObject{widget.NewHyperlink("Position", positionURL)}
		} else {
			positionCardTitle.Objects = []fyne.CanvasObject{overviewCardTitleLabel("Position")}
		}
		positionCardTitle.Refresh()
		if len(positionMetrics) > 0 {
			setOverviewSectionMetricRows(positionSection, [][]overviewMetric{positionMetrics})
		}

		setOverviewSectionMetricRows(firmwareSection, [][]overviewMetric{{
			{Label: "Firmware", Value: orUnknown(node.FirmwareVersion)},
			{Label: "Board", Value: orUnknown(node.BoardModel)},
			{Label: "Image", Value: "unavailable (placeholder)"},
		}})

		cards := make([]fyne.CanvasObject, 0, 9)
		cards = append(cards, identityCard)
		if len(powerMetrics) > 0 {
			cards = append(cards, powerCard)
		}
		if len(envMetrics) > 0 {
			cards = append(cards, environmentCard)
		}
		if len(airQualityMetrics) > 0 {
			cards = append(cards, airQualityCard)
		}
		if len(otherMetrics) > 0 {
			cards = append(cards, otherCard)
		}
		if len(positionMetrics) > 0 {
			cards = append(cards, positionCard)
		}
		cards = append(cards, adminCard, firmwareCard, actionsCard)
		setBodyCards(cards)
	}

	stop := listenNodeStoreChanges(opts.Bus, render)
	render()

	return content, stop
}

func overviewCard(title string, body fyne.CanvasObject, actions ...fyne.CanvasObject) *fyne.Container {
	return overviewCardWithTitle(overviewCardTitleLabel(title), body, actions...)
}

func overviewCardTitleLabel(title string) fyne.CanvasObject {
	return widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
}

func overviewCardWithTitle(titleLabel fyne.CanvasObject, body fyne.CanvasObject, actions ...fyne.CanvasObject) *fyne.Container {
	if len(actions) == 0 {
		return container.NewVBox(titleLabel, body)
	}
	filtered := make([]fyne.CanvasObject, 0, len(actions))
	for _, action := range actions {
		if action != nil {
			filtered = append(filtered, action)
		}
	}
	if len(filtered) == 0 {
		return container.NewVBox(titleLabel, body)
	}

	return container.NewVBox(
		container.NewHBox(titleLabel, layout.NewSpacer(), container.NewHBox(filtered...)),
		body,
	)
}

func overviewRefreshIconResource() fyne.Resource {
	app := fyne.CurrentApp()
	if app != nil {
		if res := resources.UIIconResource(resources.UIIconRefresh, app.Settings().ThemeVariant()); res != nil {
			return res
		}
	}
	if fallback := resources.UIIconResource(resources.UIIconRefresh, theme.VariantDark); fallback != nil {
		return fallback
	}

	return theme.ViewRefreshIcon()
}

func setOverviewSectionMetrics(section *fyne.Container, metrics []overviewMetric) {
	setOverviewSectionMetricRows(section, [][]overviewMetric{metrics})
}

func setOverviewSectionMetricRows(section *fyne.Container, rows [][]overviewMetric) {
	objects := make([]fyne.CanvasObject, 0, len(rows))
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		objects = append(objects, overviewMetricsGrid(row, overviewMetricsRowColumnCount(len(row))))
	}
	section.Objects = objects
	section.Refresh()
}

func overviewMetricsGrid(metrics []overviewMetric, columns int) fyne.CanvasObject {
	cells := make([]fyne.CanvasObject, 0, len(metrics))
	for _, metric := range metrics {
		label := widget.NewLabelWithStyle(metric.Label, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		cells = append(cells, container.NewVBox(label, overviewMetricValueObject(metric)))
	}

	return container.NewGridWithColumns(columns, cells...)
}

func overviewMetricValueObject(metric overviewMetric) fyne.CanvasObject {
	value := orUnknown(metric.Value)
	if metric.ColorName == "" {
		label := widget.NewLabel(value)
		label.Wrapping = fyne.TextWrapWord

		return label
	}
	style := widget.RichTextStyleInline
	style.ColorName = metric.ColorName
	rich := widget.NewRichText(&widget.TextSegment{Text: value, Style: style})

	return rich
}

func overviewMetricsColumnCount(metricCount int) int {
	switch {
	case metricCount <= 3:
		return 2
	case metricCount <= 8:
		return 3
	case metricCount <= 15:
		return 4
	default:
		return 5
	}
}

func overviewMetricsRowColumnCount(metricCount int) int {
	if metricCount < 2 {
		return 2
	}
	if metricCount > 5 {
		return 5
	}

	return metricCount
}

func overviewAgo(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}

	return formatSeenAgo(t, time.Now())
}

func overviewRSSIMetric(node domain.Node) overviewMetric {
	metric := overviewMetric{Label: "RSSI", Value: "unknown"}
	if node.RSSI != nil {
		metric.Value = fmt.Sprintf("%d dBm", *node.RSSI)
		metric.ColorName = signalThemeColorForRSSI(*node.RSSI)
	}

	return metric
}

func overviewSNRMetric(node domain.Node) overviewMetric {
	metric := overviewMetric{Label: "SNR", Value: "unknown"}
	if node.SNR != nil {
		metric.Value = fmt.Sprintf("%.2f dB", *node.SNR)
		metric.ColorName = signalThemeColorForSNR(*node.SNR)
	}

	return metric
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

func overviewPowerTelemetry(node domain.Node) string {
	return overviewMetricLines(overviewPowerTelemetryMetrics(node))
}

func overviewPowerTelemetryMetrics(node domain.Node) []overviewMetric {
	metrics := make([]overviewMetric, 0, 4)
	if node.BatteryLevel != nil {
		metrics = append(metrics, overviewMetric{Label: "Battery", Value: fmt.Sprintf("%d%%", *node.BatteryLevel)})
	}
	if node.Voltage != nil {
		metrics = append(metrics, overviewMetric{Label: "Voltage", Value: fmt.Sprintf("%.2f V", *node.Voltage)})
	}
	if node.PowerVoltage != nil {
		metrics = append(metrics, overviewMetric{Label: "Power voltage", Value: fmt.Sprintf("%.2f V", *node.PowerVoltage)})
	}
	if node.PowerCurrent != nil {
		metrics = append(metrics, overviewMetric{Label: "Power current", Value: fmt.Sprintf("%.3f A", *node.PowerCurrent)})
	}

	return metrics
}

func overviewEnvironmentTelemetry(node domain.Node) string {
	return overviewMetricLines(overviewEnvironmentTelemetryMetrics(node))
}

func overviewEnvironmentTelemetryMetrics(node domain.Node) []overviewMetric {
	metrics := make([]overviewMetric, 0, 10)
	if node.Temperature != nil {
		metrics = append(metrics, overviewMetric{Label: "Temperature", Value: fmt.Sprintf("%.1f C", *node.Temperature)})
	}
	if node.Humidity != nil {
		metrics = append(metrics, overviewMetric{Label: "Humidity", Value: fmt.Sprintf("%.1f%%", *node.Humidity)})
	}
	if node.Pressure != nil {
		metrics = append(metrics, overviewMetric{Label: "Pressure", Value: fmt.Sprintf("%.1f hPa", *node.Pressure)})
	}
	if node.SoilTemperature != nil {
		metrics = append(metrics, overviewMetric{Label: "Soil temperature", Value: fmt.Sprintf("%.1f C", *node.SoilTemperature)})
	}
	if node.SoilMoisture != nil {
		metrics = append(metrics, overviewMetric{Label: "Soil moisture", Value: fmt.Sprintf("%d%%", *node.SoilMoisture)})
	}
	if dewPoint, ok := calculateDewPointCelsius(node.Temperature, node.Humidity); ok {
		metrics = append(metrics, overviewMetric{Label: "Dew point", Value: fmt.Sprintf("%.1f C", dewPoint)})
	}
	if node.GasResistance != nil {
		metrics = append(metrics, overviewMetric{Label: "Gas resistance", Value: fmt.Sprintf("%.2f MOhm", *node.GasResistance)})
	}
	if node.Lux != nil {
		metrics = append(metrics, overviewMetric{Label: "Light", Value: fmt.Sprintf("%.1f lx", *node.Lux)})
	}
	if node.UVLux != nil {
		metrics = append(metrics, overviewMetric{Label: "UV light", Value: fmt.Sprintf("%.1f UVlx", *node.UVLux)})
	}
	if node.Radiation != nil {
		metrics = append(metrics, overviewMetric{Label: "Radiation", Value: fmt.Sprintf("%.2f uR/h", *node.Radiation)})
	}

	return metrics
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

func overviewAirQualityTelemetryMetrics(node domain.Node) []overviewMetric {
	metrics := make([]overviewMetric, 0, 1)
	if node.AirQualityIndex != nil {
		metrics = append(metrics, overviewMetric{Label: "Air quality index", Value: fmt.Sprintf("%.1f", *node.AirQualityIndex)})
	}

	return metrics
}

func overviewOtherTelemetry(node domain.Node) string {
	return overviewMetricLines(overviewOtherTelemetryMetrics(node))
}

func overviewOtherTelemetryMetrics(node domain.Node) []overviewMetric {
	metrics := make([]overviewMetric, 0, 2)
	if node.ChannelUtilization != nil {
		metrics = append(metrics, overviewMetric{Label: "Channel utilization", Value: fmt.Sprintf("%.2f%%", *node.ChannelUtilization)})
	}
	if node.AirUtilTx != nil {
		metrics = append(metrics, overviewMetric{Label: "TX air utilization", Value: fmt.Sprintf("%.2f%%", *node.AirUtilTx)})
	}

	return metrics
}

func overviewPosition(node domain.Node) string {
	return overviewMetricLines(overviewPositionMetrics(node))
}

func overviewPositionMetrics(node domain.Node) []overviewMetric {
	if node.Latitude == nil || node.Longitude == nil {
		return nil
	}
	metrics := []overviewMetric{
		{Label: "Latitude", Value: fmt.Sprintf("%.6f", *node.Latitude)},
		{Label: "Longitude", Value: fmt.Sprintf("%.6f", *node.Longitude)},
	}
	if node.Altitude != nil {
		metrics = append(metrics, overviewMetric{Label: "Altitude", Value: fmt.Sprintf("%d m", *node.Altitude)})
	}
	if node.PositionPrecisionBits != nil {
		metrics = append(metrics, overviewMetric{Label: "Precision", Value: nodeChannelPositionPrecisionLabel(*node.PositionPrecisionBits)})
	}
	relevancy := node.PositionUpdatedAt
	if relevancy.IsZero() {
		relevancy = node.LastHeardAt
	}
	metrics = append(metrics, overviewMetric{Label: "Position age", Value: overviewAgo(relevancy)})

	return metrics
}

func overviewMetricLines(metrics []overviewMetric) string {
	lines := make([]string, 0, len(metrics))
	for _, metric := range metrics {
		lines = append(lines, metric.Label+": "+metric.Value)
	}

	return strings.Join(lines, "\n")
}

func overviewRequestAction(kind radio.TelemetryRequestKind) NodeAction {
	switch kind {
	case radio.TelemetryRequestDevice:
		return NodeActionRequestDeviceMetrics
	case radio.TelemetryRequestPower:
		return NodeActionRequestPower
	case radio.TelemetryRequestEnvironment:
		return NodeActionRequestEnvironment
	case radio.TelemetryRequestAirQuality:
		return NodeActionRequestAirQuality
	default:
		return ""
	}
}

// showNodeOverviewModal shows a node in a dialog on top of nav's ones. onClose
// may be nil; it runs once, however the dialog is closed.
func showNodeOverviewModal(
	window fyne.Window,
	dep RuntimeDependencies,
	nodeID string,
	nav nodeNavigation,
	onClose func(),
) {
	if window == nil {
		return
	}
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}
	title := nodeID
	if node, ok := nodeActionRecord(dep, nodeID); ok {
		title = nodeDisplayName(node)
	}

	var modal *widget.PopUp
	var stop func()
	closed := false
	closeOverview := func() {
		if closed {
			return
		}
		closed = true
		stop()
		modal.Hide()
		if onClose != nil {
			onClose()
		}
	}
	nav = nav.withDialog(closeOverview)
	dispatch := func(action NodeAction) {
		dispatchNodeAction(window, dep, nav, nodeID, action)
	}
	opts := nodeOverviewOptions{
		Title:           title,
		NodeStore:       dep.Data.NodeStore,
		Bus:             dep.Data.Bus,
		NodeID:          func() string { return nodeID },
		ShowCloseButton: true,
		ShowActions:     true,
		OnClose:         closeOverview,
		Allowed:         func(action NodeAction) bool { return nodeActionAvailable(dep, nodeID, action) },
		OnDirectMessage: func(domain.Node) { dispatch(NodeActionDirectMessage) },
		OnTraceroute:    func(domain.Node) { dispatch(NodeActionTraceroute) },
		OnNodeSettings:  func() { dispatch(NodeActionSettings) },
		OnRequestUserInfo: func(domain.Node) {
			dispatch(NodeActionRequestUserInfo)
		},
		OnRequestTelemetry: func(_ domain.Node, kind radio.TelemetryRequestKind) {
			dispatch(overviewRequestAction(kind))
		},
		OnTelemetryLog: func(domain.Node) { dispatch(NodeActionTelemetryLog) },
		OnPositionLog:  func(domain.Node) { dispatch(NodeActionPositionLog) },
		OnIdentityLog:  func(domain.Node) { dispatch(NodeActionIdentityLog) },
		PositionMapURL: func(target domain.Node) *url.URL {
			return overviewNodePositionURL(dep, target)
		},
	}

	content, stopFn := newNodeOverviewContent(opts)
	stop = stopFn
	modal = widget.NewModalPopUp(container.NewPadded(content), window.Canvas())
	modal.Resize(fyne.NewSize(760, 560))
	modal.Show()
}

func newNodeOverviewSettingsPage(dep RuntimeDependencies) fyne.CanvasObject {
	dispatch := func(target domain.Node, action NodeAction) {
		dispatchNodeAction(nil, dep, nodeNavigation{}, target.NodeID, action)
	}
	content, _ := newNodeOverviewContent(nodeOverviewOptions{
		Title:     "Node overview",
		NodeStore: dep.Data.NodeStore,
		Bus:       dep.Data.Bus,
		NodeID: func() string {
			return currentLocalNodeID(dep)
		},
		ShowActions:   true,
		ModeLocalNode: true,
		Allowed: func(action NodeAction) bool {
			return nodeActionAvailable(dep, currentLocalNodeID(dep), action)
		},
		OnTelemetryLog: func(target domain.Node) { dispatch(target, NodeActionTelemetryLog) },
		OnPositionLog:  func(target domain.Node) { dispatch(target, NodeActionPositionLog) },
		OnIdentityLog:  func(target domain.Node) { dispatch(target, NodeActionIdentityLog) },
		PositionMapURL: func(target domain.Node) *url.URL {
			return overviewNodePositionURL(dep, target)
		},
	})

	return content
}

func overviewNodePositionURL(dep RuntimeDependencies, node domain.Node) *url.URL {
	if node.Latitude == nil || node.Longitude == nil {
		return nil
	}

	parsed, err := nodePositionMapURL(
		currentMapLinkProvider(dep),
		*node.Latitude,
		*node.Longitude,
		node.PositionPrecisionBits,
	)
	if err != nil {
		return nil
	}

	return parsed
}
