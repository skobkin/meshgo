package bus

const (
	TopicConnStatus       = "conn.status"
	TopicDownloadStatus   = "download.status"
	TopicNodeCapabilities = "node.capabilities"
	TopicUpdateSnapshot   = "update.snapshot"
	TopicRadioFrom        = "radio.from"
	TopicNodeCore         = "node.core"
	TopicNodePosition     = "node.position"
	TopicNodeTelemetry    = "node.telemetry"
	TopicNodeDiscovered   = "node.discovered"
	TopicNodeStoreChanged = "node.store.changed"
	TopicChannels         = "channels"
	TopicTextMessage      = "text.message"
	TopicMessageStatus    = "message.status"
	TopicConfigSnapshot   = "config.snapshot"
	TopicAdminMessage     = "admin.message"
	// TopicWaypoint carries domain.WaypointPacket, received and sent ones.
	TopicWaypoint = "waypoint"
	// TopicWaypointAdded carries domain.WaypointAdded, and TopicWaypointNotice
	// app.WaypointNotice.
	TopicWaypointAdded  = "waypoint.added"
	TopicWaypointNotice = "waypoint.notice"
	// TopicNodeLinks carries domain.NodeLinkReport.
	TopicNodeLinks = "node.links"
	// TopicLocalNode carries busmsg.LocalNodeInfo, and TopicClientNotification
	// busmsg.ClientNotification.
	TopicLocalNode          = "node.local"
	TopicClientNotification = "client.notification"
	TopicTraceroute         = "traceroute"
	TopicTracerouteUpdate   = "traceroute.update"
	TopicRawFrameIn         = "raw.frame.in"
	TopicRawFrameOut        = "raw.frame.out"
	TopicFirmwareNotices    = "app.firmware_notices"
	TopicFirmwareAlerts     = "app.firmware_alerts"
	// TopicMQTTProxyStatus carries busmsg.MQTTProxyStatusChanged.
	TopicMQTTProxyStatus = "mqtt_proxy.status"
	// TopicPacketActivity carries busmsg.PacketActivity.
	TopicPacketActivity = "packet.activity"
	// TopicPacketHeard carries busmsg.PacketHeard, and TopicGatewayPacket
	// busmsg.GatewayPacket.
	TopicPacketHeard   = "packet.heard"
	TopicGatewayPacket = "packet.gateway"
)
