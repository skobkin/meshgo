package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadSecuritySettings(ctx context.Context, target NodeSettingsTarget) (NodeSecuritySettings, error) {
	cfg, err := s.loadConfig(ctx, target, generated.AdminMessage_SECURITY_CONFIG, "get_config.security")
	if err != nil {
		return NodeSecuritySettings{}, err
	}
	security := cfg.GetSecurity()
	if security == nil {
		return NodeSecuritySettings{}, fmt.Errorf("security config payload is empty")
	}

	return NodeSecuritySettings{
		NodeID:              strings.TrimSpace(target.NodeID),
		PublicKey:           cloneBytes(security.GetPublicKey()),
		PrivateKey:          cloneBytes(security.GetPrivateKey()),
		AdminKeys:           cloneBytesList(security.GetAdminKey()),
		IsManaged:           security.GetIsManaged(),
		SerialEnabled:       security.GetSerialEnabled(),
		DebugLogAPIEnabled:  security.GetDebugLogApiEnabled(),
		AdminChannelEnabled: security.GetAdminChannelEnabled(),

		PacketSignaturePolicy: int32(security.GetPacketSignaturePolicy()),
	}, nil
}

func (s *NodeSettingsService) SaveSecuritySettings(ctx context.Context, target NodeSettingsTarget, settings NodeSecuritySettings) error {
	return updateConfig(ctx, s, target, "set_config.security", generated.AdminMessage_SECURITY_CONFIG,
		(*generated.Config).GetSecurity, func(security *generated.Config_SecurityConfig) {
			security.PublicKey = cloneBytes(settings.PublicKey)
			security.PrivateKey = cloneBytes(settings.PrivateKey)
			security.AdminKey = cloneBytesList(settings.AdminKeys)
			security.IsManaged = settings.IsManaged
			security.SerialEnabled = settings.SerialEnabled
			security.DebugLogApiEnabled = settings.DebugLogAPIEnabled
			security.AdminChannelEnabled = settings.AdminChannelEnabled
			security.PacketSignaturePolicy = generated.Config_SecurityConfig_PacketSignaturePolicy(settings.PacketSignaturePolicy)
		})
}
