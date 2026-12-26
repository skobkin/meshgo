package app

import (
	"bytes"
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

type saveCase struct {
	name string
	// hold gives the node a filled section and returns it.
	hold func(*settingsNode) proto.Message
	// resave saves what it has just loaded.
	resave func(context.Context, *NodeSettingsService, NodeSettingsTarget) error
	// save saves zero settings, without loading first.
	save func(context.Context, *NodeSettingsService, NodeSettingsTarget) error
	// roundTrip loads, changes every field, saves, and loads again. It returns
	// what was saved and what was loaded.
	roundTrip func(context.Context, *NodeSettingsService, NodeSettingsTarget, func(reflect.Value)) (any, any, error)
	// sentSection picks the section out of a message, or returns nil.
	sentSection func(*generated.AdminMessage) proto.Message
}

func saveCaseOf[S any](
	name string,
	hold func(*settingsNode) proto.Message,
	load func(*NodeSettingsService, context.Context, NodeSettingsTarget) (S, error),
	save func(*NodeSettingsService, context.Context, NodeSettingsTarget, S) error,
	sentSection func(*generated.AdminMessage) proto.Message,
) saveCase {
	return saveCase{
		name: name,
		hold: hold,
		resave: func(ctx context.Context, s *NodeSettingsService, target NodeSettingsTarget) error {
			settings, err := load(s, ctx, target)
			if err != nil {
				return err
			}

			return save(s, ctx, target, settings)
		},
		save: func(ctx context.Context, s *NodeSettingsService, target NodeSettingsTarget) error {
			var settings S

			return save(s, ctx, target, settings)
		},
		roundTrip: func(ctx context.Context, s *NodeSettingsService, target NodeSettingsTarget, change func(reflect.Value)) (any, any, error) {
			settings, err := load(s, ctx, target)
			if err != nil {
				return nil, nil, err
			}
			value := reflect.ValueOf(&settings).Elem()
			for i := range value.NumField() {
				if field := value.Type().Field(i); field.IsExported() && field.Name != "NodeID" && field.Name != "HamLicensedUnknown" &&
					// The security keys are read-only.
					field.Name != "PublicKey" && field.Name != "PrivateKey" &&
					!strings.HasSuffix(field.Name, "Unsupported") {
					change(value.Field(i))
				}
			}
			if err := save(s, ctx, target, settings); err != nil {
				return nil, nil, err
			}
			got, err := load(s, ctx, target)

			// The fixed position is set by a command and isn't a part of the section.
			for _, loaded := range []*S{&settings, &got} {
				value := reflect.ValueOf(loaded).Elem()
				for _, name := range []string{"FixedLatitude", "FixedLongitude", "FixedAltitude", "RemoveFixedPosition"} {
					if field := value.FieldByName(name); field.IsValid() {
						field.SetZero()
					}
				}
				// An empty list is as good as none.
				for i := range value.NumField() {
					if field := value.Field(i); field.CanSet() && field.Kind() == reflect.Slice && field.Len() == 0 {
						field.SetZero()
					}
				}
			}

			return settings, got, err
		},
		sentSection: sentSection,
	}
}

func changeValue(value reflect.Value) {
	switch value.Kind() {
	case reflect.Bool:
		value.SetBool(!value.Bool())
	case reflect.Int32, reflect.Int64, reflect.Int:
		value.SetInt(value.Int() + 1)
	case reflect.Uint8, reflect.Uint32, reflect.Uint64, reflect.Uint:
		value.SetUint(value.Uint() + 1)
	case reflect.Float32, reflect.Float64:
		value.SetFloat(value.Float() + 1)
	case reflect.String:
		value.SetString(value.String() + "y")
	case reflect.Slice:
		element := reflect.New(value.Type().Elem()).Elem()
		changeValue(element)
		value.Set(reflect.Append(value, element))
	case reflect.Pointer:
		next := reflect.New(value.Type().Elem())
		if !value.IsNil() {
			next.Elem().Set(value.Elem())
		}
		changeValue(next.Elem())
		value.Set(next)
	default:
		panic("unexpected kind " + value.Kind().String())
	}
}

func configHolder(kind generated.AdminMessage_ConfigType, config *generated.Config, section proto.Message) func(*settingsNode) proto.Message {
	return func(n *settingsNode) proto.Message {
		filled(section)
		n.configs[kind] = config

		return section
	}
}

func moduleHolder(kind generated.AdminMessage_ModuleConfigType, config *generated.ModuleConfig, section proto.Message) func(*settingsNode) proto.Message {
	return func(n *settingsNode) proto.Message {
		filled(section)
		n.modules[kind] = config

		return section
	}
}

func sentConfig[S interface {
	proto.Message
	comparable
}](get func(*generated.Config) S) func(*generated.AdminMessage) proto.Message {
	return func(m *generated.AdminMessage) proto.Message {
		var none S
		if section := get(m.GetSetConfig()); section != none {
			return section
		}

		return nil
	}
}

func sentModule[S interface {
	proto.Message
	comparable
}](get func(*generated.ModuleConfig) S) func(*generated.AdminMessage) proto.Message {
	return func(m *generated.AdminMessage) proto.Message {
		var none S
		if section := get(m.GetSetModuleConfig()); section != none {
			return section
		}

		return nil
	}
}

//nolint:staticcheck // firmware before 2.8 still runs Range Test
func saveCases() []saveCase {
	type service = NodeSettingsService
	var (
		device    = &generated.Config_DeviceConfig{}
		position  = &generated.Config_PositionConfig{}
		power     = &generated.Config_PowerConfig{}
		network   = &generated.Config_NetworkConfig{}
		display   = &generated.Config_DisplayConfig{}
		lora      = &generated.Config_LoRaConfig{}
		bluetooth = &generated.Config_BluetoothConfig{}
		security  = &generated.Config_SecurityConfig{}

		mqtt      = &generated.ModuleConfig_MQTTConfig{}
		serial    = &generated.ModuleConfig_SerialConfig{}
		extNotif  = &generated.ModuleConfig_ExternalNotificationConfig{}
		forward   = &generated.ModuleConfig_StoreForwardConfig{}
		rangeTest = &generated.ModuleConfig_RangeTestConfig{}
		telemetry = &generated.ModuleConfig_TelemetryConfig{}
		canned    = &generated.ModuleConfig_CannedMessageConfig{}
		audio     = &generated.ModuleConfig_AudioConfig{}
		hardware  = &generated.ModuleConfig_RemoteHardwareConfig{}
		neighbor  = &generated.ModuleConfig_NeighborInfoConfig{}
		lighting  = &generated.ModuleConfig_AmbientLightingConfig{}
		sensor    = &generated.ModuleConfig_DetectionSensorConfig{}
		pax       = &generated.ModuleConfig_PaxcounterConfig{}
		status    = &generated.ModuleConfig_StatusMessageConfig{}
		tak       = &generated.ModuleConfig_TAKConfig{}
	)

	return []saveCase{
		saveCaseOf("user",
			func(n *settingsNode) proto.Message {
				n.owner = filled(&generated.User{})
				n.owner.Id = mustLocalNodeTarget().NodeID

				return n.owner
			},
			(*service).LoadUserSettings, (*service).SaveUserSettings,
			func(m *generated.AdminMessage) proto.Message {
				owner := m.GetSetOwner()
				if owner == nil {
					return nil
				}

				return owner
			}),
		saveCaseOf("device",
			configHolder(generated.AdminMessage_DEVICE_CONFIG, &generated.Config{PayloadVariant: &generated.Config_Device{Device: device}}, device),
			(*service).LoadDeviceSettings, (*service).SaveDeviceSettings, sentConfig((*generated.Config).GetDevice)),
		saveCaseOf("position",
			configHolder(generated.AdminMessage_POSITION_CONFIG, &generated.Config{PayloadVariant: &generated.Config_Position{Position: position}}, position),
			(*service).LoadPositionSettings,
			func(s *service, ctx context.Context, target NodeSettingsTarget, settings NodePositionSettings) error {
				coordinate := 1.0
				settings.FixedLatitude, settings.FixedLongitude = &coordinate, &coordinate

				return s.SavePositionSettings(ctx, target, settings)
			},
			sentConfig((*generated.Config).GetPosition)),
		saveCaseOf("power",
			configHolder(generated.AdminMessage_POWER_CONFIG, &generated.Config{PayloadVariant: &generated.Config_Power{Power: power}}, power),
			(*service).LoadPowerSettings, (*service).SavePowerSettings, sentConfig((*generated.Config).GetPower)),
		saveCaseOf("network",
			configHolder(generated.AdminMessage_NETWORK_CONFIG, &generated.Config{PayloadVariant: &generated.Config_Network{Network: network}}, network),
			(*service).LoadNetworkSettings, (*service).SaveNetworkSettings, sentConfig((*generated.Config).GetNetwork)),
		saveCaseOf("display",
			configHolder(generated.AdminMessage_DISPLAY_CONFIG, &generated.Config{PayloadVariant: &generated.Config_Display{Display: display}}, display),
			(*service).LoadDisplaySettings, (*service).SaveDisplaySettings, sentConfig((*generated.Config).GetDisplay)),
		saveCaseOf("lora",
			configHolder(generated.AdminMessage_LORA_CONFIG, &generated.Config{PayloadVariant: &generated.Config_Lora{Lora: lora}}, lora),
			(*service).LoadLoRaSettings, (*service).SaveLoRaSettings, sentConfig((*generated.Config).GetLora)),
		saveCaseOf("bluetooth",
			configHolder(generated.AdminMessage_BLUETOOTH_CONFIG, &generated.Config{PayloadVariant: &generated.Config_Bluetooth{Bluetooth: bluetooth}}, bluetooth),
			(*service).LoadBluetoothSettings, (*service).SaveBluetoothSettings, sentConfig((*generated.Config).GetBluetooth)),
		saveCaseOf("security",
			configHolder(generated.AdminMessage_SECURITY_CONFIG, &generated.Config{PayloadVariant: &generated.Config_Security{Security: security}}, security),
			(*service).LoadSecuritySettings, (*service).SaveSecuritySettings, sentConfig((*generated.Config).GetSecurity)),
		saveCaseOf("mqtt",
			moduleHolder(generated.AdminMessage_MQTT_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_Mqtt{Mqtt: mqtt}}, mqtt),
			(*service).LoadMQTTSettings, (*service).SaveMQTTSettings, sentModule((*generated.ModuleConfig).GetMqtt)),
		saveCaseOf("serial",
			moduleHolder(generated.AdminMessage_SERIAL_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_Serial{Serial: serial}}, serial),
			(*service).LoadSerialSettings, (*service).SaveSerialSettings, sentModule((*generated.ModuleConfig).GetSerial)),
		saveCaseOf("external notification",
			moduleHolder(generated.AdminMessage_EXTNOTIF_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_ExternalNotification{ExternalNotification: extNotif}}, extNotif),
			(*service).LoadExternalNotificationSettings, (*service).SaveExternalNotificationSettings, sentModule((*generated.ModuleConfig).GetExternalNotification)),
		saveCaseOf("store and forward",
			moduleHolder(generated.AdminMessage_STOREFORWARD_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_StoreForward{StoreForward: forward}}, forward),
			(*service).LoadStoreForwardSettings, (*service).SaveStoreForwardSettings, sentModule((*generated.ModuleConfig).GetStoreForward)),
		saveCaseOf("range test",
			moduleHolder(generated.AdminMessage_RANGETEST_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_RangeTest{RangeTest: rangeTest}}, rangeTest),
			(*service).LoadRangeTestSettings, (*service).SaveRangeTestSettings, sentModule((*generated.ModuleConfig).GetRangeTest)),
		saveCaseOf("telemetry",
			moduleHolder(generated.AdminMessage_TELEMETRY_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_Telemetry{Telemetry: telemetry}}, telemetry),
			(*service).LoadTelemetrySettings, (*service).SaveTelemetrySettings, sentModule((*generated.ModuleConfig).GetTelemetry)),
		saveCaseOf("canned message",
			moduleHolder(generated.AdminMessage_CANNEDMSG_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_CannedMessage{CannedMessage: canned}}, canned),
			(*service).LoadCannedMessageSettings, (*service).SaveCannedMessageSettings, sentModule((*generated.ModuleConfig).GetCannedMessage)),
		saveCaseOf("audio",
			moduleHolder(generated.AdminMessage_AUDIO_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_Audio{Audio: audio}}, audio),
			(*service).LoadAudioSettings, (*service).SaveAudioSettings, sentModule((*generated.ModuleConfig).GetAudio)),
		saveCaseOf("remote hardware",
			moduleHolder(generated.AdminMessage_REMOTEHARDWARE_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_RemoteHardware{RemoteHardware: hardware}}, hardware),
			(*service).LoadRemoteHardwareSettings, (*service).SaveRemoteHardwareSettings, sentModule((*generated.ModuleConfig).GetRemoteHardware)),
		saveCaseOf("neighbor info",
			moduleHolder(generated.AdminMessage_NEIGHBORINFO_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_NeighborInfo{NeighborInfo: neighbor}}, neighbor),
			(*service).LoadNeighborInfoSettings, (*service).SaveNeighborInfoSettings, sentModule((*generated.ModuleConfig).GetNeighborInfo)),
		saveCaseOf("ambient lighting",
			moduleHolder(generated.AdminMessage_AMBIENTLIGHTING_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_AmbientLighting{AmbientLighting: lighting}}, lighting),
			(*service).LoadAmbientLightingSettings, (*service).SaveAmbientLightingSettings, sentModule((*generated.ModuleConfig).GetAmbientLighting)),
		saveCaseOf("detection sensor",
			moduleHolder(generated.AdminMessage_DETECTIONSENSOR_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_DetectionSensor{DetectionSensor: sensor}}, sensor),
			(*service).LoadDetectionSensorSettings, (*service).SaveDetectionSensorSettings, sentModule((*generated.ModuleConfig).GetDetectionSensor)),
		saveCaseOf("paxcounter",
			moduleHolder(generated.AdminMessage_PAXCOUNTER_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_Paxcounter{Paxcounter: pax}}, pax),
			(*service).LoadPaxcounterSettings, (*service).SavePaxcounterSettings, sentModule((*generated.ModuleConfig).GetPaxcounter)),
		saveCaseOf("status message",
			moduleHolder(generated.AdminMessage_STATUSMESSAGE_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_Statusmessage{Statusmessage: status}}, status),
			(*service).LoadStatusMessageSettings, (*service).SaveStatusMessageSettings, sentModule((*generated.ModuleConfig).GetStatusmessage)),
		saveCaseOf("tak",
			moduleHolder(generated.AdminMessage_TAK_CONFIG, &generated.ModuleConfig{PayloadVariant: &generated.ModuleConfig_Tak{Tak: tak}}, tak),
			(*service).LoadTAKSettings, (*service).SaveTAKSettings, sentModule((*generated.ModuleConfig).GetTak)),
	}
}

func sectionSent(t *testing.T, node *settingsNode, pick func(*generated.AdminMessage) proto.Message) proto.Message {
	t.Helper()
	for _, sent := range node.written() {
		if section := pick(sent.message); section != nil {
			return section
		}
	}
	t.Fatal("the section was not sent")

	return nil
}

// Saving settings as they were loaded must not change anything, including what
// MeshGo doesn't show.
func TestSaveKeepsWhatTheNodeHas(t *testing.T) {
	for _, tc := range saveCases() {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			want := tc.hold(node)

			if err := tc.resave(t.Context(), service, mustLocalNodeTarget()); err != nil {
				t.Fatalf("save: %v", err)
			}

			if got := sectionSent(t, node, tc.sentSection); !proto.Equal(got, want) {
				t.Fatalf("sent\n%v\nwant\n%v", got, want)
			}
		})
	}
}

func TestSaveSendsNothingWhenTheReadFails(t *testing.T) {
	for _, tc := range saveCases() {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			tc.hold(node)
			node.hook = func(sent sentAdmin) bool {
				node.status(sent.id, domain.MessageStatusFailed)

				return true
			}

			if err := tc.save(t.Context(), service, mustLocalNodeTarget()); err == nil {
				t.Fatal("want an error")
			}

			if written := node.written(); len(written) != 0 {
				t.Fatalf("sent %v", written[0].message)
			}
		})
	}
}

func TestSaveSendsClearedFields(t *testing.T) {
	service, node := newSettingsNode(t)
	display := filled(&generated.Config_DisplayConfig{})
	node.configs[generated.AdminMessage_DISPLAY_CONFIG] = &generated.Config{PayloadVariant: &generated.Config_Display{Display: display}}

	if err := service.SaveDisplaySettings(t.Context(), mustLocalNodeTarget(), NodeDisplaySettings{}); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := sectionSent(t, node, sentConfig((*generated.Config).GetDisplay)).(*generated.Config_DisplayConfig)
	if got.GetScreenOnSecs() != 0 || got.GetFlipScreen() || got.GetUnits() != 0 {
		t.Fatalf("cleared fields were kept: %v", got)
	}
	if !got.GetBearingsViewRadar() || !got.GetRadarFavoritesOnly() {
		t.Fatalf("hidden fields were reset: %v", got)
	}
}

func TestSaveDoesNotCreateEmptyNestedMessages(t *testing.T) {
	service, node := newSettingsNode(t)
	node.configs[generated.AdminMessage_NETWORK_CONFIG] = &generated.Config{
		PayloadVariant: &generated.Config_Network{Network: &generated.Config_NetworkConfig{}},
	}
	node.modules[generated.AdminMessage_MQTT_CONFIG] = &generated.ModuleConfig{
		PayloadVariant: &generated.ModuleConfig_Mqtt{Mqtt: &generated.ModuleConfig_MQTTConfig{}},
	}

	if err := service.SaveNetworkSettings(t.Context(), mustLocalNodeTarget(), NodeNetworkSettings{}); err != nil {
		t.Fatalf("save network: %v", err)
	}
	if err := service.SaveMQTTSettings(t.Context(), mustLocalNodeTarget(), NodeMQTTSettings{}); err != nil {
		t.Fatalf("save MQTT: %v", err)
	}

	if got := sectionSent(t, node, sentConfig((*generated.Config).GetNetwork)).(*generated.Config_NetworkConfig); got.Ipv4Config != nil {
		t.Fatalf("created ipv4_config: %v", got)
	}
	if got := sectionSent(t, node, sentModule((*generated.ModuleConfig).GetMqtt)).(*generated.ModuleConfig_MQTTConfig); got.MapReportSettings != nil {
		t.Fatalf("created map_report_settings: %v", got)
	}
}

func TestSaveRemoteHardwareKeepsPinsByGPIO(t *testing.T) {
	service, node := newSettingsNode(t)
	node.modules[generated.AdminMessage_REMOTEHARDWARE_CONFIG] = &generated.ModuleConfig{
		PayloadVariant: &generated.ModuleConfig_RemoteHardware{RemoteHardware: &generated.ModuleConfig_RemoteHardwareConfig{
			AvailablePins: []*generated.RemoteHardwarePin{
				{GpioPin: 4, Name: "relay", Type: generated.RemoteHardwarePinType_DIGITAL_WRITE},
				{GpioPin: 5, Name: "door", Type: generated.RemoteHardwarePinType_DIGITAL_READ},
			},
		}},
	}

	err := service.SaveRemoteHardwareSettings(t.Context(), mustLocalNodeTarget(), NodeRemoteHardwareSettings{AvailablePins: []uint32{5, 6}})
	if err != nil {
		t.Fatalf("save: %v", err)
	}

	got := sectionSent(t, node, sentModule((*generated.ModuleConfig).GetRemoteHardware)).(*generated.ModuleConfig_RemoteHardwareConfig)
	pins := got.GetAvailablePins()
	if len(pins) != 2 || pins[0].GetGpioPin() != 5 || pins[0].GetName() != "door" ||
		pins[0].GetType() != generated.RemoteHardwarePinType_DIGITAL_READ || pins[1].GetGpioPin() != 6 || pins[1].GetName() != "" {
		t.Fatalf("pins: %v", pins)
	}
}

func TestSaveRemoteHardwareWithRepeatedGPIOs(t *testing.T) {
	pin := func(gpio uint32, name string) *generated.RemoteHardwarePin {
		return &generated.RemoteHardwarePin{GpioPin: gpio, Name: name}
	}
	tests := []struct {
		current []*generated.RemoteHardwarePin
		gpios   []uint32
		want    []string
	}{
		{[]*generated.RemoteHardwarePin{pin(4, "a"), pin(4, "b")}, []uint32{4, 4}, []string{"a", "b"}},
		{[]*generated.RemoteHardwarePin{pin(4, "a"), pin(4, "b")}, []uint32{4}, []string{"a"}},
		{[]*generated.RemoteHardwarePin{pin(4, "a")}, []uint32{4, 4}, []string{"a", ""}},
	}
	for _, tc := range tests {
		var got []string
		for _, sent := range remoteHardwarePins(tc.current, tc.gpios) {
			got = append(got, sent.GetName())
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("%v: names %q, want %q", tc.gpios, got, tc.want)
		}
	}
}

// Saving other values than the node has, and nothing at all over filled ones,
// must show up in what is loaded afterwards.
func TestSaveWritesEveryShownField(t *testing.T) {
	for _, tc := range saveCases() {
		for name, change := range map[string]func(reflect.Value){"other values": changeValue, "zero values": reflect.Value.SetZero} {
			t.Run(tc.name+": "+name, func(t *testing.T) {
				service, node := newSettingsNode(t)
				tc.hold(node)
				node.storeWrites = true

				want, got, err := tc.roundTrip(t.Context(), service, mustLocalNodeTarget(), change)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("loaded\n%+v\nsaved\n%+v", got, want)
				}
			})
		}
	}
}

func TestSaveUserKeepsAnUnknownLicenseFlag(t *testing.T) {
	service, node := newSettingsNode(t)
	node.owner = &generated.User{IsLicensed: true}

	settings := NodeUserSettings{LongName: "n", HamLicensedUnknown: true}
	if err := service.SaveUserSettings(t.Context(), mustLocalNodeTarget(), settings); err != nil {
		t.Fatalf("save: %v", err)
	}

	for _, sent := range node.written() {
		if owner := sent.message.GetSetOwner(); owner != nil && !owner.GetIsLicensed() {
			t.Fatal("licensed mode was switched off")
		}
	}
}

func TestSaveSecurityKeepsTheNodesKeys(t *testing.T) {
	service, node := newSettingsNode(t)
	node.storeWrites = true
	node.configs[generated.AdminMessage_SECURITY_CONFIG] = &generated.Config{PayloadVariant: &generated.Config_Security{
		Security: &generated.Config_SecurityConfig{PublicKey: []byte{1}, PrivateKey: []byte{2}},
	}}

	stale := NodeSecuritySettings{PublicKey: []byte{3}, PrivateKey: []byte{4}, SerialEnabled: true}
	if err := service.SaveSecuritySettings(t.Context(), mustLocalNodeTarget(), stale); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := service.LoadSecuritySettings(t.Context(), mustLocalNodeTarget())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !bytes.Equal(got.PublicKey, []byte{1}) || !bytes.Equal(got.PrivateKey, []byte{2}) || !got.SerialEnabled {
		t.Fatalf("loaded %+v", got)
	}
}
