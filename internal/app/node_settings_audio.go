package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadAudioSettings(ctx context.Context, target NodeSettingsTarget) (NodeAudioSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_AUDIO_CONFIG, "get_module_config.audio")
	if err != nil {
		return NodeAudioSettings{}, err
	}
	audio := cfg.GetAudio()
	if audio == nil {
		return NodeAudioSettings{}, fmt.Errorf("audio module config payload is empty")
	}

	return NodeAudioSettings{
		NodeID:        strings.TrimSpace(target.NodeID),
		Codec2Enabled: audio.GetCodec2Enabled(),
		PTTPin:        audio.GetPttPin(),
		Bitrate:       int32(audio.GetBitrate()),
		I2SWordSelect: audio.GetI2SWs(),
		I2SDataIn:     audio.GetI2SSd(),
		I2SDataOut:    audio.GetI2SDin(),
		I2SClock:      audio.GetI2SSck(),
	}, nil
}

func (s *NodeSettingsService) SaveAudioSettings(ctx context.Context, target NodeSettingsTarget, settings NodeAudioSettings) error {
	return updateModuleConfig(ctx, s, target, "set_module_config.audio", generated.AdminMessage_AUDIO_CONFIG,
		(*generated.ModuleConfig).GetAudio, func(audio *generated.ModuleConfig_AudioConfig) {
			audio.Codec2Enabled = settings.Codec2Enabled
			audio.PttPin = settings.PTTPin
			audio.Bitrate = generated.ModuleConfig_AudioConfig_Audio_Baud(settings.Bitrate)
			audio.I2SWs = settings.I2SWordSelect
			audio.I2SSd = settings.I2SDataIn
			audio.I2SDin = settings.I2SDataOut
			audio.I2SSck = settings.I2SClock
		})
}
