package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// FirmwareVersion is a comparable release number: 2.7.26 is 20726. Zero means
// unknown, so that "version >= FirmwareVersion2_8" holds only if it is known.
type FirmwareVersion int

// FirmwareVersion2_8 starts the changes which have no schema metadata.
const FirmwareVersion2_8 FirmwareVersion = 20800

const (
	firmware2_6_5  FirmwareVersion = 20605
	firmware2_7_17 FirmwareVersion = 20717
	firmware2_7_18 FirmwareVersion = 20718

	longNameBytes       = 24
	legacyLongNameBytes = 39
)

var firmwareVersionPattern = regexp.MustCompile(`(\d{1,2})\.(\d{1,2})\.(\d{1,2})`)

// ParseFirmwareVersion reads a version like "2.8.4.24904d0" or "v2.7.26" the way
// Android's DeviceVersion does. It returns zero for anything else.
func ParseFirmwareVersion(raw string) FirmwareVersion {
	if strings.Count(raw, ".") == 1 {
		raw += ".0"
	}
	match := firmwareVersionPattern.FindStringSubmatch(raw)
	if match == nil {
		return 0
	}
	version := 0
	for _, part := range match[1:] {
		number, err := strconv.Atoi(part)
		if err != nil {
			return 0
		}
		version = version*100 + number
	}

	return FirmwareVersion(version)
}

// Known reports whether the version was read.
func (v FirmwareVersion) Known() bool {
	return v > 0
}

// String returns "2.8.4", or "" if the version is unknown.
func (v FirmwareVersion) String() string {
	if !v.Known() {
		return ""
	}

	return fmt.Sprintf("%d.%d.%d", v/10000, v/100%100, v%100)
}

// UnavailableReason tells why something is not offered.
type UnavailableReason int

const (
	Available UnavailableReason = iota
	// UnavailableNeedsFirmware means that the node's firmware is older than Firmware.
	UnavailableNeedsFirmware
	// UnavailableRemoved means that firmware dropped it in the Firmware release.
	UnavailableRemoved
	// UnavailableDeprecated means that the schema retired it without naming a release.
	UnavailableDeprecated
	// UnavailableUnsupported means that no firmware release implements it.
	UnavailableUnsupported
)

// Availability is the answer to whether something can be offered to the user.
type Availability struct {
	Reason UnavailableReason
	// Firmware is the release which the reason refers to, if it has one.
	Firmware FirmwareVersion
}

// OK reports whether it can be offered.
func (a Availability) OK() bool {
	return a.Reason == Available
}

// NodeCapabilitiesSource is what a NodeCapabilities is made of. Nil means that
// the node hasn't told it.
type NodeCapabilitiesSource struct {
	Metadata      *generated.DeviceMetadata
	RegionPresets *generated.LoRaRegionPresetMap
	Licensed      *bool
	Role          *generated.Config_DeviceConfig_Role
}

// NodeCapabilities is what is known about the connected node. It never changes.
// The zero value knows nothing and offers everything that any firmware has.
type NodeCapabilities struct {
	source  NodeCapabilitiesSource
	version FirmwareVersion
}

// NewNodeCapabilities copies source, so that the caller can't change the result.
func NewNodeCapabilities(source NodeCapabilitiesSource) NodeCapabilities {
	// Firmware with lockdown blanks the metadata for a client which hasn't logged
	// in. Taken at its word, it would hide Bluetooth and Network.
	if source.Metadata.GetFirmwareVersion() == "" {
		source.Metadata = nil
	} else {
		source.Metadata = proto.CloneOf(source.Metadata)
	}
	source.RegionPresets = proto.CloneOf(source.RegionPresets)
	if source.Licensed != nil {
		licensed := *source.Licensed
		source.Licensed = &licensed
	}
	if source.Role != nil {
		role := *source.Role
		source.Role = &role
	}

	return NodeCapabilities{source: source, version: ParseFirmwareVersion(source.Metadata.GetFirmwareVersion())}
}

// FirmwareVersion is zero if unknown.
func (c NodeCapabilities) FirmwareVersion() FirmwareVersion {
	return c.version
}

// atLeast treats an unknown version as new enough.
func (c NodeCapabilities) atLeast(minimum FirmwareVersion) bool {
	return !c.version.Known() || c.version >= minimum
}

// between applies the releases which added and dropped something. Zero means
// that there is no such release.
func (c NodeCapabilities) between(since, removed FirmwareVersion) Availability {
	if !c.atLeast(since) {
		return Availability{Reason: UnavailableNeedsFirmware, Firmware: since}
	}
	if removed.Known() && c.version >= removed {
		return Availability{Reason: UnavailableRemoved, Firmware: removed}
	}

	return Availability{}
}

// OffersField tells whether a config field is worth showing, from the releases
// which its schema declares, like Android's Capabilities.offers. isSet is true if
// the node holds a value: a retired field stays visible then. message only names
// the type, for example &meshtasticpb.ModuleConfig{}, which is where the releases
// of whole modules are declared; LocalModuleConfig lacks them. It panics on a
// field name which the message doesn't have.
func (c NodeCapabilities) OffersField(message proto.Message, field string, isSet bool) Availability {
	descriptor := message.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(field))
	if descriptor == nil {
		panic(fmt.Sprintf("no field %q in %T", field, message))
	}
	options, _ := descriptor.Options().(*descriptorpb.FieldOptions)
	metadata, _ := proto.GetExtension(options, generated.E_FieldMetadata).(*generated.FieldMetadata)

	// FieldMetadata.deprecated is never filled in Go descriptors.
	return c.offers(metadata, options.GetDeprecated(), isSet)
}

// OffersEnumValue is OffersField for a value of a dropdown. Regions and modem
// presets follow SupportsRegion and SupportsPreset. A page must keep the node's
// current region and preset selectable by itself, as they are not offered if the
// firmware is too old for them.
func (c NodeCapabilities) OffersEnumValue(value protoreflect.Enum, isSet bool) Availability {
	// By name and number, as a pointer is a protoreflect.Enum too.
	name, number := value.Descriptor().FullName(), value.Number()
	switch name {
	case generated.Config_LoRaConfig_RegionCode(0).Descriptor().FullName():
		return keepSet(c.SupportsRegion(generated.Config_LoRaConfig_RegionCode(number)), isSet)
	case generated.Config_LoRaConfig_ModemPreset(0).Descriptor().FullName():
		return keepSet(c.SupportsPreset(generated.Config_LoRaConfig_ModemPreset(number)), isSet)
	case generated.ModuleConfig_SerialConfig_Serial_Mode(0).Descriptor().FullName():
		// Android hides it unless set (SerialConfigItemList.kt), and the schema
		// doesn't say so.
		if number == generated.ModuleConfig_SerialConfig_MODBUS.Number() && !isSet {
			return Availability{Reason: UnavailableUnsupported}
		}
	case generated.ModuleConfig_AudioConfig_Audio_Baud(0).Descriptor().FullName():
		switch generated.ModuleConfig_AudioConfig_Audio_Baud(number) {
		// Android hides these until a firmware release has them
		// (Capabilities.supportsCodec2Modes700cAnd450).
		case generated.ModuleConfig_AudioConfig_CODEC2_700C, generated.ModuleConfig_AudioConfig_CODEC2_450:
			if !isSet {
				return Availability{Reason: UnavailableUnsupported}
			}
		// The schema deprecates them, but older firmware runs them
		// (AudioConfigItemList.kt).
		case generated.ModuleConfig_AudioConfig_CODEC2_700, //nolint:staticcheck // still valid
			generated.ModuleConfig_AudioConfig_CODEC2_700B: //nolint:staticcheck // still valid
			return Availability{}
		}
	}
	descriptor := value.Descriptor().Values().ByNumber(number)
	if descriptor == nil {
		if isSet {
			return Availability{}
		}

		return Availability{Reason: UnavailableUnsupported}
	}
	options, _ := descriptor.Options().(*descriptorpb.EnumValueOptions)
	metadata, _ := proto.GetExtension(options, generated.E_EnumValueMetadata).(*generated.FieldMetadata)

	return c.offers(metadata, options.GetDeprecated(), isSet)
}

// keepSet keeps a set value on offer unless the firmware is too old for it.
func keepSet(result Availability, isSet bool) Availability {
	if isSet && result.Reason != UnavailableNeedsFirmware {
		return Availability{}
	}

	return result
}

func (c NodeCapabilities) offers(metadata *generated.FieldMetadata, deprecated, isSet bool) Availability {
	since := ParseFirmwareVersion(metadata.GetSinceFirmware())
	removed := ParseFirmwareVersion(metadata.GetDeprecatedSince())
	result := c.between(since, removed)
	if result.Reason == UnavailableNeedsFirmware {
		return result
	}
	if isSet {
		return Availability{}
	}
	if result.OK() && deprecated && !removed.Known() {
		return Availability{Reason: UnavailableDeprecated}
	}

	return result
}

// SupportsRegion follows Android's RegionInfo table, as the schema has no
// releases for new regions. Keep the node's current region selectable anyway.
func (c NodeCapabilities) SupportsRegion(region generated.Config_LoRaConfig_RegionCode) Availability {
	switch region {
	case generated.Config_LoRaConfig_EU_874, generated.Config_LoRaConfig_EU_917:
		return Availability{Reason: UnavailableUnsupported}
	case generated.Config_LoRaConfig_UA_868: //nolint:staticcheck // still valid on firmware before 2.8
		return c.between(0, FirmwareVersion2_8)
	case generated.Config_LoRaConfig_EU_866,
		generated.Config_LoRaConfig_EU_N_868,
		generated.Config_LoRaConfig_ITU1_2M,
		generated.Config_LoRaConfig_ITU2_2M,
		generated.Config_LoRaConfig_ITU3_2M,
		generated.Config_LoRaConfig_ITU2_125CM,
		generated.Config_LoRaConfig_ITU1_70CM,
		generated.Config_LoRaConfig_ITU2_70CM,
		generated.Config_LoRaConfig_ITU3_70CM:
		return c.between(FirmwareVersion2_8, 0)
	}
	if region.Descriptor().Values().ByNumber(region.Number()) == nil {
		return Availability{Reason: UnavailableUnsupported}
	}

	return Availability{}
}

// SupportsPreset follows Android's ChannelOption table. Don't use OffersEnumValue
// for presets: the schema deprecates LONG_SLOW, which firmware still has. Keep
// the node's current preset selectable anyway.
func (c NodeCapabilities) SupportsPreset(preset generated.Config_LoRaConfig_ModemPreset) Availability {
	switch preset {
	case generated.Config_LoRaConfig_VERY_LONG_SLOW: //nolint:staticcheck // still valid on old firmware
		return c.between(0, firmware2_6_5)
	case generated.Config_LoRaConfig_LONG_TURBO:
		return c.between(firmware2_7_17, 0)
	case generated.Config_LoRaConfig_MEDIUM_TURBO,
		generated.Config_LoRaConfig_LITE_FAST,
		generated.Config_LoRaConfig_LITE_SLOW,
		generated.Config_LoRaConfig_NARROW_FAST,
		generated.Config_LoRaConfig_NARROW_SLOW,
		generated.Config_LoRaConfig_TINY_FAST,
		generated.Config_LoRaConfig_TINY_SLOW:
		return c.between(FirmwareVersion2_8, 0)
	}
	if preset.Descriptor().Values().ByNumber(preset.Number()) == nil {
		return Availability{Reason: UnavailableUnsupported}
	}

	return Availability{}
}

// ExcludesModule reports whether the module is compiled out of the firmware.
func (c NodeCapabilities) ExcludesModule(module generated.ExcludedModules) bool {
	return c.source.Metadata.GetExcludedModules()&uint32(module) != 0 //nolint:gosec // the values are bits of the field
}

// HasBluetooth is true if unknown, like the three below.
func (c NodeCapabilities) HasBluetooth() bool {
	return c.source.Metadata == nil || c.source.Metadata.GetHasBluetooth()
}

// HasNetwork reports whether there is anything for network settings to configure.
func (c NodeCapabilities) HasNetwork() bool {
	return c.HasWifi() || c.HasEthernet()
}

func (c NodeCapabilities) HasWifi() bool {
	return c.source.Metadata == nil || c.source.Metadata.GetHasWifi()
}

func (c NodeCapabilities) HasEthernet() bool {
	return c.source.Metadata == nil || c.source.Metadata.GetHasEthernet()
}

// MaxLongNameBytes is the size, in bytes, of the long name which the node keeps.
func (c NodeCapabilities) MaxLongNameBytes() int {
	if c.version >= FirmwareVersion2_8 {
		return longNameBytes
	}

	return legacyLongNameBytes
}

// SupportsCodingRateOverride reports whether a coding rate above the preset's own
// takes effect while a preset is used.
func (c NodeCapabilities) SupportsCodingRateOverride() bool {
	return c.atLeast(firmware2_7_18)
}

// SignatureSupport tells whether the node can sign and check packets.
type SignatureSupport int

const (
	// SignatureUnknown means that the node hasn't sent its metadata.
	SignatureUnknown SignatureSupport = iota
	SignatureSupported
	SignatureFirmwareTooOld
	// SignatureNotBuilt means that the firmware is new enough but was built without it.
	SignatureNotBuilt
)

// SignatureSupport is SignatureSupported only if the node says so.
func (c NodeCapabilities) SignatureSupport() SignatureSupport {
	switch {
	case c.source.Metadata == nil:
		return SignatureUnknown
	case c.source.Metadata.GetHasXeddsa():
		return SignatureSupported
	case !c.atLeast(FirmwareVersion2_8):
		return SignatureFirmwareTooOld
	default:
		return SignatureNotBuilt
	}
}

// Licensed reports whether the owner is a licensed operator, if that is known.
func (c NodeCapabilities) Licensed() (licensed, known bool) {
	if c.source.Licensed == nil {
		return false, false
	}

	return *c.source.Licensed, true
}

// DeviceRole returns the node's device role, if that is known.
func (c NodeCapabilities) DeviceRole() (generated.Config_DeviceConfig_Role, bool) {
	if c.source.Role == nil {
		return generated.Config_DeviceConfig_CLIENT, false
	}

	return *c.source.Role, true
}
