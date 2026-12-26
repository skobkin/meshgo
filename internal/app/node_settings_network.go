package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadNetworkSettings(ctx context.Context, target NodeSettingsTarget) (NodeNetworkSettings, error) {
	cfg, err := s.loadConfig(ctx, target, generated.AdminMessage_NETWORK_CONFIG, "get_config.network")
	if err != nil {
		return NodeNetworkSettings{}, err
	}
	network := cfg.GetNetwork()
	if network == nil {
		return NodeNetworkSettings{}, fmt.Errorf("network config payload is empty")
	}

	settings := NodeNetworkSettings{
		NodeID:           strings.TrimSpace(target.NodeID),
		WifiEnabled:      network.GetWifiEnabled(),
		WifiSSID:         network.GetWifiSsid(),
		WifiPSK:          network.GetWifiPsk(),
		NTPServer:        network.GetNtpServer(),
		EthernetEnabled:  network.GetEthEnabled(),
		AddressMode:      int32(network.GetAddressMode()),
		RsyslogServer:    network.GetRsyslogServer(),
		EnabledProtocols: network.GetEnabledProtocols(),
		IPv6Enabled:      network.GetIpv6Enabled(),
	}
	if ipv4 := network.GetIpv4Config(); ipv4 != nil {
		settings.IPv4Address = ipv4.GetIp()
		settings.IPv4Gateway = ipv4.GetGateway()
		settings.IPv4Subnet = ipv4.GetSubnet()
		settings.IPv4DNS = ipv4.GetDns()
	}

	return settings, nil
}

func (s *NodeSettingsService) SaveNetworkSettings(ctx context.Context, target NodeSettingsTarget, settings NodeNetworkSettings) error {
	return updateConfig(ctx, s, target, "set_config.network", generated.AdminMessage_NETWORK_CONFIG,
		(*generated.Config).GetNetwork, func(network *generated.Config_NetworkConfig) {
			network.WifiEnabled = settings.WifiEnabled
			network.WifiSsid = settings.WifiSSID
			network.WifiPsk = settings.WifiPSK
			network.NtpServer = strings.TrimSpace(settings.NTPServer)
			network.EthEnabled = settings.EthernetEnabled
			network.AddressMode = generated.Config_NetworkConfig_AddressMode(settings.AddressMode)
			network.RsyslogServer = strings.TrimSpace(settings.RsyslogServer)
			network.EnabledProtocols = settings.EnabledProtocols
			network.Ipv6Enabled = settings.IPv6Enabled
			// A node without static addresses has no ipv4_config at all.
			if network.Ipv4Config == nil && settings.IPv4Address|settings.IPv4Gateway|settings.IPv4Subnet|settings.IPv4DNS != 0 {
				network.Ipv4Config = &generated.Config_NetworkConfig_IpV4Config{}
			}
			if ipv4 := network.Ipv4Config; ipv4 != nil {
				ipv4.Ip = settings.IPv4Address
				ipv4.Gateway = settings.IPv4Gateway
				ipv4.Subnet = settings.IPv4Subnet
				ipv4.Dns = settings.IPv4DNS
			}
		})
}
