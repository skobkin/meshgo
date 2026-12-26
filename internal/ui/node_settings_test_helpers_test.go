package ui

import (
	"context"
	"sync/atomic"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

type nodeSettingsActionSpy struct {
	loadSecurityCalls      atomic.Int32
	loadLoRaCalls          atomic.Int32
	loadChannelsCalls      atomic.Int32
	loadPositionCalls      atomic.Int32
	loadPowerCalls         atomic.Int32
	loadDisplayCalls       atomic.Int32
	loadBluetoothCalls     atomic.Int32
	loadNetworkCalls       atomic.Int32
	loadMQTTCalls          atomic.Int32
	loadSerialCalls        atomic.Int32
	loadExternalCalls      atomic.Int32
	loadStoreForwardCalls  atomic.Int32
	loadRangeTestCalls     atomic.Int32
	loadTelemetryCalls     atomic.Int32
	loadCannedMessageCalls atomic.Int32
	loadAudioCalls         atomic.Int32
	loadRemoteHardwareCall atomic.Int32
	loadNeighborInfoCalls  atomic.Int32
	loadAmbientLightCalls  atomic.Int32
	loadDetectionCalls     atomic.Int32
	loadPaxCalls           atomic.Int32
	loadStatusMessageCalls atomic.Int32
	loadTAKCalls           atomic.Int32

	savedDisplay atomic.Pointer[app.NodeDisplaySettings]
	savedSerial  atomic.Pointer[app.NodeSerialSettings]
	serialErr    error
	savedAudio   atomic.Pointer[app.NodeAudioSettings]
	mqtt         app.NodeMQTTSettings
	// mqttSaves, if set, holds every MQTT save until it gets a value.
	mqttSaves chan struct{}

	// saves counts every save of any section. holdLoads, if set, holds every
	// load until it is closed, and loadErr fails them.
	saves     atomic.Int32
	holdLoads atomic.Pointer[chan struct{}]
	loadErr   atomic.Pointer[error]

	// saveChannels, if set, decides how a channel save ends.
	saveChannels func() error

	tak      app.NodeTAKSettings
	savedTAK atomic.Pointer[app.NodeTAKSettings]

	canned        app.NodeCannedMessageSettings
	audio         app.NodeAudioSettings
	serial        app.NodeSerialSettings
	display       app.NodeDisplaySettings
	security      app.NodeSecuritySettings
	savedSecurity atomic.Pointer[app.NodeSecuritySettings]

	user      app.NodeUserSettings
	userErr   error
	savedUser atomic.Pointer[app.NodeUserSettings]
	// userLoads, if set, holds every load until it gets its result from here, and
	// userSaves every save until it gets a value.
	userLoads     chan app.NodeUserSettings
	userSaves     chan struct{}
	userLoadCalls atomic.Int32

	// lacksStrings is a node without the ringtone and the canned messages.
	lacksStrings bool

	channels      []app.NodeChannelSettings
	savedChannels atomic.Pointer[[]app.NodeChannelSettings]
}

func newNodeSettingsRuntimeDeps(spy *nodeSettingsActionSpy) RuntimeDependencies {
	return RuntimeDependencies{
		Data: DataDependencies{
			LocalNodeID: func() string { return "!00000001" },
			CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
				return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, true
			},
		},
		Actions: ActionDependencies{
			NodeSettings: spy,
		},
	}
}

func (s *nodeSettingsActionSpy) LoadUserSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeUserSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeUserSettings{}, err
	}

	s.userLoadCalls.Add(1)
	user := s.user
	if s.userLoads != nil {
		user = <-s.userLoads
	}
	user.NodeID = target.NodeID

	return user, s.userErr
}

func (s *nodeSettingsActionSpy) SaveUserSettings(_ context.Context, _ app.NodeSettingsTarget, settings app.NodeUserSettings) error {
	s.saves.Add(1)

	s.savedUser.Store(&settings)
	if s.userSaves != nil {
		<-s.userSaves
	}

	return nil
}

func (s *nodeSettingsActionSpy) LoadSecuritySettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeSecuritySettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeSecuritySettings{}, err
	}

	s.loadSecurityCalls.Add(1)

	security := s.security
	security.NodeID = target.NodeID

	return security, nil
}

func (s *nodeSettingsActionSpy) SaveSecuritySettings(_ context.Context, _ app.NodeSettingsTarget, settings app.NodeSecuritySettings) error {
	s.saves.Add(1)

	s.savedSecurity.Store(&settings)

	return nil
}

func (s *nodeSettingsActionSpy) LoadLoRaSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeLoRaSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeLoRaSettings{}, err
	}

	s.loadLoRaCalls.Add(1)

	return app.NodeLoRaSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveLoRaSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeLoRaSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadChannelSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeChannelSettingsList, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeChannelSettingsList{}, err
	}

	s.loadChannelsCalls.Add(1)

	return app.NodeChannelSettingsList{NodeID: target.NodeID, MaxSlots: app.NodeChannelMaxSlots, Channels: s.channels}, nil
}

func (s *nodeSettingsActionSpy) SaveChannelSettings(_ context.Context, _ app.NodeSettingsTarget, list app.NodeChannelSettingsList) error {
	s.saves.Add(1)

	s.savedChannels.Store(&list.Channels)
	if s.saveChannels != nil {
		return s.saveChannels()
	}

	return nil
}

func (s *nodeSettingsActionSpy) LoadDeviceSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeDeviceSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeDeviceSettings{}, err
	}

	return app.NodeDeviceSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveDeviceSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeDeviceSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadPositionSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodePositionSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodePositionSettings{}, err
	}

	s.loadPositionCalls.Add(1)

	return app.NodePositionSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SavePositionSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodePositionSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadPowerSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodePowerSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodePowerSettings{}, err
	}

	s.loadPowerCalls.Add(1)

	return app.NodePowerSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SavePowerSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodePowerSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadDisplaySettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeDisplaySettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeDisplaySettings{}, err
	}

	s.loadDisplayCalls.Add(1)

	display := s.display
	display.NodeID = target.NodeID

	return display, nil
}

func (s *nodeSettingsActionSpy) SaveDisplaySettings(_ context.Context, _ app.NodeSettingsTarget, settings app.NodeDisplaySettings) error {
	s.saves.Add(1)

	s.savedDisplay.Store(&settings)

	return nil
}

func (s *nodeSettingsActionSpy) LoadBluetoothSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeBluetoothSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeBluetoothSettings{}, err
	}

	s.loadBluetoothCalls.Add(1)

	return app.NodeBluetoothSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveBluetoothSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeBluetoothSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadNetworkSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeNetworkSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeNetworkSettings{}, err
	}

	s.loadNetworkCalls.Add(1)

	return app.NodeNetworkSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveNetworkSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeNetworkSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadMQTTSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeMQTTSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeMQTTSettings{}, err
	}

	s.loadMQTTCalls.Add(1)

	mqtt := s.mqtt
	mqtt.NodeID = target.NodeID

	return mqtt, nil
}

func (s *nodeSettingsActionSpy) SaveMQTTSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeMQTTSettings) error {
	s.saves.Add(1)

	if s.mqttSaves != nil {
		<-s.mqttSaves
	}

	return nil
}

func (s *nodeSettingsActionSpy) LoadSerialSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeSerialSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeSerialSettings{}, err
	}

	s.loadSerialCalls.Add(1)

	serial := s.serial
	serial.NodeID = target.NodeID

	return serial, s.serialErr
}

func (s *nodeSettingsActionSpy) SaveSerialSettings(_ context.Context, _ app.NodeSettingsTarget, settings app.NodeSerialSettings) error {
	s.saves.Add(1)

	s.savedSerial.Store(&settings)

	return nil
}

func (s *nodeSettingsActionSpy) LoadExternalNotificationSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeExternalNotificationSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeExternalNotificationSettings{}, err
	}

	s.loadExternalCalls.Add(1)

	return app.NodeExternalNotificationSettings{NodeID: target.NodeID, RingtoneUnsupported: s.lacksStrings}, nil
}

func (s *nodeSettingsActionSpy) SaveExternalNotificationSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeExternalNotificationSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadStoreForwardSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeStoreForwardSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeStoreForwardSettings{}, err
	}

	s.loadStoreForwardCalls.Add(1)

	return app.NodeStoreForwardSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveStoreForwardSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeStoreForwardSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadRangeTestSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeRangeTestSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeRangeTestSettings{}, err
	}

	s.loadRangeTestCalls.Add(1)

	return app.NodeRangeTestSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveRangeTestSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeRangeTestSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadTelemetrySettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeTelemetrySettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeTelemetrySettings{}, err
	}

	s.loadTelemetryCalls.Add(1)

	return app.NodeTelemetrySettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveTelemetrySettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeTelemetrySettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadCannedMessageSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeCannedMessageSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeCannedMessageSettings{}, err
	}

	s.loadCannedMessageCalls.Add(1)

	canned := s.canned
	canned.NodeID = target.NodeID
	canned.MessagesUnsupported = s.lacksStrings

	return canned, nil
}

func (s *nodeSettingsActionSpy) SaveCannedMessageSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeCannedMessageSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadAudioSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeAudioSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeAudioSettings{}, err
	}

	s.loadAudioCalls.Add(1)

	audio := s.audio
	audio.NodeID = target.NodeID

	return audio, nil
}

func (s *nodeSettingsActionSpy) SaveAudioSettings(_ context.Context, _ app.NodeSettingsTarget, settings app.NodeAudioSettings) error {
	s.saves.Add(1)

	s.savedAudio.Store(&settings)

	return nil
}

func (s *nodeSettingsActionSpy) LoadRemoteHardwareSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeRemoteHardwareSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeRemoteHardwareSettings{}, err
	}

	s.loadRemoteHardwareCall.Add(1)

	return app.NodeRemoteHardwareSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveRemoteHardwareSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeRemoteHardwareSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadNeighborInfoSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeNeighborInfoSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeNeighborInfoSettings{}, err
	}

	s.loadNeighborInfoCalls.Add(1)

	return app.NodeNeighborInfoSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveNeighborInfoSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeNeighborInfoSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadAmbientLightingSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeAmbientLightingSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeAmbientLightingSettings{}, err
	}

	s.loadAmbientLightCalls.Add(1)

	return app.NodeAmbientLightingSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveAmbientLightingSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeAmbientLightingSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadDetectionSensorSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeDetectionSensorSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeDetectionSensorSettings{}, err
	}

	s.loadDetectionCalls.Add(1)

	return app.NodeDetectionSensorSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveDetectionSensorSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeDetectionSensorSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadPaxcounterSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodePaxcounterSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodePaxcounterSettings{}, err
	}

	s.loadPaxCalls.Add(1)

	return app.NodePaxcounterSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SavePaxcounterSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodePaxcounterSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) LoadStatusMessageSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeStatusMessageSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeStatusMessageSettings{}, err
	}

	s.loadStatusMessageCalls.Add(1)

	return app.NodeStatusMessageSettings{NodeID: target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) SaveStatusMessageSettings(_ context.Context, _ app.NodeSettingsTarget, _ app.NodeStatusMessageSettings) error {
	s.saves.Add(1)

	return nil
}

func (s *nodeSettingsActionSpy) ExportProfile(_ context.Context, target app.NodeSettingsTarget) (*generated.DeviceProfile, error) {
	return &generated.DeviceProfile{LongName: &target.NodeID}, nil
}

func (s *nodeSettingsActionSpy) ImportProfile(
	_ context.Context,
	_ app.NodeSettingsTarget,
	_ *generated.DeviceProfile,
	_ app.NodeProfileImportOptions,
) error {
	return nil
}

func (s *nodeSettingsActionSpy) RebootNode(_ context.Context, _ app.NodeSettingsTarget) error {
	return nil
}

func (s *nodeSettingsActionSpy) ShutdownNode(_ context.Context, _ app.NodeSettingsTarget) error {
	return nil
}

func (s *nodeSettingsActionSpy) FactoryResetNode(_ context.Context, _ app.NodeSettingsTarget) error {
	return nil
}

func (s *nodeSettingsActionSpy) ResetNodeDB(_ context.Context, _ app.NodeSettingsTarget, _ bool) error {
	return nil
}

func (s *nodeSettingsActionSpy) SecurityLoadCalls() int  { return int(s.loadSecurityCalls.Load()) }
func (s *nodeSettingsActionSpy) LoRaLoadCalls() int      { return int(s.loadLoRaCalls.Load()) }
func (s *nodeSettingsActionSpy) PositionLoadCalls() int  { return int(s.loadPositionCalls.Load()) }
func (s *nodeSettingsActionSpy) ChannelsLoadCalls() int  { return int(s.loadChannelsCalls.Load()) }
func (s *nodeSettingsActionSpy) PowerLoadCalls() int     { return int(s.loadPowerCalls.Load()) }
func (s *nodeSettingsActionSpy) DisplayLoadCalls() int   { return int(s.loadDisplayCalls.Load()) }
func (s *nodeSettingsActionSpy) BluetoothLoadCalls() int { return int(s.loadBluetoothCalls.Load()) }
func (s *nodeSettingsActionSpy) NetworkLoadCalls() int   { return int(s.loadNetworkCalls.Load()) }
func (s *nodeSettingsActionSpy) MQTTLoadCalls() int      { return int(s.loadMQTTCalls.Load()) }
func (s *nodeSettingsActionSpy) SerialLoadCalls() int    { return int(s.loadSerialCalls.Load()) }
func (s *nodeSettingsActionSpy) ExternalLoadCalls() int  { return int(s.loadExternalCalls.Load()) }
func (s *nodeSettingsActionSpy) StoreForwardLoadCalls() int {
	return int(s.loadStoreForwardCalls.Load())
}
func (s *nodeSettingsActionSpy) RangeTestLoadCalls() int { return int(s.loadRangeTestCalls.Load()) }
func (s *nodeSettingsActionSpy) TelemetryLoadCalls() int { return int(s.loadTelemetryCalls.Load()) }
func (s *nodeSettingsActionSpy) CannedMessageLoadCalls() int {
	return int(s.loadCannedMessageCalls.Load())
}
func (s *nodeSettingsActionSpy) AudioLoadCalls() int { return int(s.loadAudioCalls.Load()) }
func (s *nodeSettingsActionSpy) RemoteHardwareLoadCalls() int {
	return int(s.loadRemoteHardwareCall.Load())
}
func (s *nodeSettingsActionSpy) NeighborInfoLoadCalls() int {
	return int(s.loadNeighborInfoCalls.Load())
}
func (s *nodeSettingsActionSpy) AmbientLightingLoadCalls() int {
	return int(s.loadAmbientLightCalls.Load())
}
func (s *nodeSettingsActionSpy) DetectionLoadCalls() int { return int(s.loadDetectionCalls.Load()) }
func (s *nodeSettingsActionSpy) PaxLoadCalls() int       { return int(s.loadPaxCalls.Load()) }
func (s *nodeSettingsActionSpy) StatusMessageLoadCalls() int {
	return int(s.loadStatusMessageCalls.Load())
}

func (s *nodeSettingsActionSpy) LoadTAKSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeTAKSettings, error) {
	if err := s.holdLoad(); err != nil {
		return app.NodeTAKSettings{}, err
	}

	s.loadTAKCalls.Add(1)
	tak := s.tak
	tak.NodeID = target.NodeID

	return tak, nil
}

func (s *nodeSettingsActionSpy) SaveTAKSettings(_ context.Context, _ app.NodeSettingsTarget, settings app.NodeTAKSettings) error {
	s.saves.Add(1)

	s.savedTAK.Store(&settings)

	return nil
}

func (s *nodeSettingsActionSpy) TAKLoadCalls() int { return int(s.loadTAKCalls.Load()) }

func (s *nodeSettingsActionSpy) holdLoad() error {
	if hold := s.holdLoads.Load(); hold != nil {
		<-*hold
	}
	if err := s.loadErr.Load(); err != nil {
		return *err
	}

	return nil
}
