package app

import (
	"errors"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// NodeSettingsTarget identifies which node should be read/modified.
// IsLocal is reserved for future remote editing support.
type NodeSettingsTarget struct {
	NodeID  string
	IsLocal bool
	// LocalNodeID is the connected node through which a remote one is reached.
	// For a local target NodeID tells that.
	LocalNodeID string
}

// NodeUserSettings contains editable owner/user settings.
type NodeUserSettings struct {
	NodeID      string
	LongName    string
	ShortName   string
	HamLicensed bool
	// HamLicensedUnknown keeps the node's HAM flag on save; HamLicensed is for
	// after it has been loaded.
	HamLicensedUnknown bool
	IsUnmessageable    bool
}

// NodeSecuritySettings contains editable security config settings.
type NodeSecuritySettings struct {
	NodeID    string
	PublicKey []byte
	//nolint:gosec // Private key bytes are intentionally modeled for device settings read/write.
	PrivateKey            []byte
	AdminKeys             [][]byte
	IsManaged             bool
	SerialEnabled         bool
	DebugLogAPIEnabled    bool
	AdminChannelEnabled   bool
	PacketSignaturePolicy int32
}

// NodeLoRaSettings contains editable LoRa config settings.
type NodeLoRaSettings struct {
	NodeID              string
	UsePreset           bool
	ModemPreset         int32
	Bandwidth           uint32
	SpreadFactor        uint32
	CodingRate          uint32
	FrequencyOffset     float32
	Region              int32
	HopLimit            uint32
	TxEnabled           bool
	TxPower             int32
	ChannelNum          uint32
	OverrideDutyCycle   bool
	Sx126XRxBoostedGain bool
	OverrideFrequency   float32
	PaFanDisabled       bool
	IgnoreIncoming      []uint32
	IgnoreMqtt          bool
	ConfigOkToMqtt      bool
	// FemLnaMode and SerialHalOnly are intentionally tracked even though they
	// are not exposed in UI, so unrelated save operations preserve them.
	FemLnaMode    int32
	SerialHalOnly bool
}

// NodeDeviceSettings contains editable device config settings.
type NodeDeviceSettings struct {
	NodeID                 string
	Role                   int32
	ButtonGPIO             uint32
	BuzzerGPIO             uint32
	RebroadcastMode        int32
	NodeInfoBroadcastSecs  uint32
	DoubleTapAsButtonPress bool
	DisableTripleClick     bool
	Tzdef                  string
	LedHeartbeatDisabled   bool
	BuzzerMode             int32
}

// NodePositionSettings contains editable position config settings.
type NodePositionSettings struct {
	NodeID                            string
	PositionBroadcastSecs             uint32
	PositionBroadcastSmartEnabled     bool
	FixedPosition                     bool
	FixedLatitude                     *float64
	FixedLongitude                    *float64
	FixedAltitude                     *int32
	RemoveFixedPosition               bool
	GpsUpdateInterval                 uint32
	PositionFlags                     uint32
	RxGPIO                            uint32
	TxGPIO                            uint32
	BroadcastSmartMinimumDistance     uint32
	BroadcastSmartMinimumIntervalSecs uint32
	GpsEnGPIO                         uint32
	GpsMode                           int32
}

// NodePowerSettings contains editable power config settings.
type NodePowerSettings struct {
	NodeID                     string
	IsPowerSaving              bool
	OnBatteryShutdownAfterSecs uint32
	AdcMultiplierOverride      float32
	WaitBluetoothSecs          uint32
	SdsSecs                    uint32
	LsSecs                     uint32
	MinWakeSecs                uint32
	DeviceBatteryInaAddress    uint32
	PowermonEnables            uint64
}

// NodeDisplaySettings contains editable display config settings.
type NodeDisplaySettings struct {
	NodeID                 string
	ScreenOnSecs           uint32
	AutoScreenCarouselSecs uint32
	CompassNorthTop        bool
	FlipScreen             bool
	Units                  int32
	Oled                   int32
	DisplayMode            int32
	HeadingBold            bool
	WakeOnTapOrMotion      bool
	CompassOrientation     int32
	Use12HClock            bool
	UseLongNodeName        bool
	EnableMessageBubbles   bool
}

// NodeBluetoothSettings contains editable Bluetooth config settings.
type NodeBluetoothSettings struct {
	NodeID   string
	Enabled  bool
	Mode     int32
	FixedPIN uint32
}

// NodeNetworkSettings contains editable network config settings.
type NodeNetworkSettings struct {
	NodeID           string
	WifiEnabled      bool
	WifiSSID         string
	WifiPSK          string
	NTPServer        string
	EthernetEnabled  bool
	AddressMode      int32
	IPv4Address      uint32
	IPv4Gateway      uint32
	IPv4Subnet       uint32
	IPv4DNS          uint32
	RsyslogServer    string
	EnabledProtocols uint32
	IPv6Enabled      bool
}

// NodeMQTTSettings contains editable MQTT module settings.
type NodeMQTTSettings struct {
	NodeID   string
	Enabled  bool
	Address  string
	Username string
	//nolint:gosec // Password is intentionally modeled for MQTT settings read/write.
	Password                      string
	EncryptionEnabled             bool
	JSONEnabled                   bool
	TLSEnabled                    bool
	Root                          string
	ProxyToClientEnabled          bool
	MapReportingEnabled           bool
	MapReportPublishIntervalSecs  uint32
	MapReportPositionPrecision    uint32
	MapReportShouldReportLocation bool
}

// NodeRangeTestSettings contains editable Range Test module settings.
type NodeRangeTestSettings struct {
	NodeID string
	// ClearOnReboot is intentionally tracked even though not exposed in UI yet,
	// so save operations preserve device-side value for hidden fields.
	ClearOnReboot bool
	Enabled       bool
	Sender        uint32
	Save          bool
}

// NodeSerialSettings contains editable Serial module settings.
type NodeSerialSettings struct {
	NodeID                    string
	Enabled                   bool
	EchoEnabled               bool
	RXGPIO                    uint32
	TXGPIO                    uint32
	Baud                      int32
	Timeout                   uint32
	Mode                      int32
	OverrideConsoleSerialPort bool
}

// NodeExternalNotificationSettings contains editable External Notification module settings.
type NodeExternalNotificationSettings struct {
	NodeID             string
	Enabled            bool
	OutputMS           uint32
	OutputGPIO         uint32
	OutputVibraGPIO    uint32
	OutputBuzzerGPIO   uint32
	OutputActiveHigh   bool
	AlertMessageLED    bool
	AlertMessageVibra  bool
	AlertMessageBuzzer bool
	AlertBellLED       bool
	AlertBellVibra     bool
	AlertBellBuzzer    bool
	UsePWMBuzzer       bool
	NagTimeoutSecs     uint32
	Ringtone           string
	// RingtoneUnsupported is set on load. A save leaves the ringtone alone then.
	RingtoneUnsupported bool
	UseI2SAsBuzzer      bool
}

// NodeStoreForwardSettings contains editable Store & Forward module settings.
type NodeStoreForwardSettings struct {
	NodeID              string
	Enabled             bool
	Heartbeat           bool
	Records             uint32
	HistoryReturnMax    uint32
	HistoryReturnWindow uint32
	IsServer            bool
}

// NodeTelemetrySettings contains editable Telemetry module settings.
type NodeTelemetrySettings struct {
	NodeID                        string
	DeviceUpdateInterval          uint32
	EnvironmentUpdateInterval     uint32
	EnvironmentMeasurementEnabled bool
	EnvironmentScreenEnabled      bool
	EnvironmentDisplayFahrenheit  bool
	AirQualityEnabled             bool
	AirQualityInterval            uint32
	PowerMeasurementEnabled       bool
	PowerUpdateInterval           uint32
	PowerScreenEnabled            bool
	HealthMeasurementEnabled      bool
	HealthUpdateInterval          uint32
	HealthScreenEnabled           bool
	DeviceTelemetryEnabled        bool
	AirQualityScreenEnabled       bool
}

// NodeCannedMessageSettings contains editable Canned Message module settings.
type NodeCannedMessageSettings struct {
	NodeID                string
	Rotary1Enabled        bool
	InputBrokerPinA       uint32
	InputBrokerPinB       uint32
	InputBrokerPinPress   uint32
	InputBrokerEventCW    int32
	InputBrokerEventCCW   int32
	InputBrokerEventPress int32
	UpDown1Enabled        bool
	Enabled               bool
	AllowInputSource      string
	SendBell              bool
	Messages              string
	// MessagesUnsupported is set on load. A save leaves the messages alone then.
	MessagesUnsupported bool
}

// NodeAudioSettings contains editable Audio module settings.
type NodeAudioSettings struct {
	NodeID        string
	Codec2Enabled bool
	PTTPin        uint32
	Bitrate       int32
	I2SWordSelect uint32
	I2SDataIn     uint32
	I2SDataOut    uint32
	I2SClock      uint32
}

// NodeRemoteHardwareSettings contains editable Remote Hardware module settings.
type NodeRemoteHardwareSettings struct {
	NodeID                  string
	Enabled                 bool
	AllowUndefinedPinAccess bool
	AvailablePins           []uint32
}

// NodeNeighborInfoSettings contains editable Neighbor Info module settings.
type NodeNeighborInfoSettings struct {
	NodeID             string
	Enabled            bool
	UpdateIntervalSecs uint32
	TransmitOverLoRa   bool
}

// NodeAmbientLightingSettings contains editable Ambient Lighting module settings.
type NodeAmbientLightingSettings struct {
	NodeID   string
	LEDState bool
	Current  uint32
	Red      uint32
	Green    uint32
	Blue     uint32
}

// NodeDetectionSensorSettings contains editable Detection Sensor module settings.
type NodeDetectionSensorSettings struct {
	NodeID               string
	Enabled              bool
	MinimumBroadcastSecs uint32
	StateBroadcastSecs   uint32
	SendBell             bool
	Name                 string
	MonitorPin           uint32
	DetectionTriggerType int32
	UsePullup            bool
}

// NodePaxcounterSettings contains editable Paxcounter module settings.
type NodePaxcounterSettings struct {
	NodeID             string
	Enabled            bool
	UpdateIntervalSecs uint32
	WifiThreshold      int32
	BLEThreshold       int32
}

// NodeStatusMessageSettings contains editable Status Message module settings.
type NodeStatusMessageSettings struct {
	NodeID     string
	NodeStatus string
}

// NodeChannelSettings contains editable settings for one channel row.
type NodeChannelSettings struct {
	Name              string
	PSK               []byte
	ID                uint32
	UplinkEnabled     bool
	DownlinkEnabled   bool
	PositionPrecision uint32
	Muted             bool
	// source is the message from the node, or nil for a new channel. It holds
	// what has no field here; the fields above always win over it.
	source *generated.ChannelSettings
	// slot is the channel's slot in the node plus 1, or 0 for a new channel.
	// PlaceNodeChannels decides where a channel goes.
	slot int
}

// NodeChannelSettingsList contains editable channel list settings.
type NodeChannelSettingsList struct {
	NodeID   string
	MaxSlots int
	Channels []NodeChannelSettings
	// Slots tells where the node has each of the loaded Channels, which leave out
	// disabled slots. A save takes the place of a channel from the channel itself.
	Slots []NodeChannelSlot
	// Loaded is the list which Channels were edited from. A save with CheckLoaded
	// set is refused if the node's channels have changed since. A flag of its
	// own, as a node without channels has a nil list.
	Loaded      []NodeChannelSettings
	CheckLoaded bool
}

// ErrNodeChannelsChanged refuses a save which would undo changes made to the
// node's channels since they were loaded.
var ErrNodeChannelsChanged = errors.New("the channels on the node have changed since they were loaded")

// NodeChannelSlot is the place of a channel in the node.
type NodeChannelSlot struct {
	Index   int
	Primary bool
}

// NodeProfileImportOptions controls optional parts of a device profile import.
type NodeProfileImportOptions struct {
	KeepExistingChannels bool
}

// NodeTAKSettings contains editable TAK module settings.
type NodeTAKSettings struct {
	NodeID string
	Team   int32
	Role   int32
}

// NodeProfileSection is a part of a device profile which can be left out.
type NodeProfileSection int

const (
	NodeProfileSectionTAK NodeProfileSection = iota + 1
	NodeProfileSectionTrafficManagement
	NodeProfileSectionMeshBeacon
	// NodeProfileSectionLicensed is the owner's licensed flag.
	NodeProfileSectionLicensed
	// NodeProfileSectionUnknown is what a newer schema has added.
	NodeProfileSectionUnknown
	// NodeProfileSectionFixedCoordinates is where a node with a fixed position is.
	NodeProfileSectionFixedCoordinates
	// NodeProfileSectionLongName is the end of a long name which the node cuts.
	NodeProfileSectionLongName
	// NodeProfileSectionRingtone and NodeProfileSectionCannedMessages are
	// strings which the node didn't answer for.
	NodeProfileSectionRingtone
	NodeProfileSectionCannedMessages
	// NodeProfileSectionMQTT and NodeProfileSectionSerial are not written where
	// that would cut off a Bluetooth connection.
	NodeProfileSectionMQTT
	NodeProfileSectionSerial
)

// NodeProfileSkip is a section which an export or import has left out.
type NodeProfileSkip struct {
	Section NodeProfileSection
	// Availability tells why the node lacks the section, if that is the reason.
	Availability Availability
	// Limit is the number of bytes which the node keeps of a long name.
	Limit int
}
