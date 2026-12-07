package atvv

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// ATVV GATT service & characteristic UUIDs (with standard 16-bit Battery & Device Info UUIDs).
const (
	ServiceUUID           = "AB5E0001-5A21-4F05-BC7D-AF01F617B664"
	TransmitCharUUID      = "AB5E0002-5A21-4F05-BC7D-AF01F617B664"
	AudioCharUUID         = "AB5E0003-5A21-4F05-BC7D-AF01F617B664"
	ControlCharUUID       = "AB5E0004-5A21-4F05-BC7D-AF01F617B664"
	BatteryServiceUUID    = "180F"
	BatteryLevelCharUUID  = "2A19"
	BatteryStatusCharUUID = "2BED"
	DeviceInfoServiceUUID = "180A"
	ModelNumberCharUUID   = "2A24"
)

const (
	DefaultFrameSize = 120
	CodecADPCM8K     = byte(0x01)
	CodecADPCM16K    = byte(0x02)
)

// GetCapabilitiesV10 returns the ATVV v1.0 GET_CAPS command payload.
func GetCapabilitiesV10() []byte {
	return []byte{0x0A, 0x01, 0x00, 0x00, 0x03, 0x03}
}

// MicrophoneOpen returns the ATVV MIC_OPEN command payload for the negotiated protocol version.
func MicrophoneOpen(version uint16, codec byte) []byte {
	if version >= 0x0100 {
		return []byte{0x0C, 0x00}
	}
	return []byte{0x0C, 0x00, codec}
}

// MicrophoneClose returns the ATVV MIC_CLOSE command payload for the negotiated protocol version.
func MicrophoneClose(version uint16, sessionID byte) []byte {
	if version >= 0x0100 {
		return []byte{0x0D, sessionID}
	}
	return []byte{0x0D}
}

// MicrophoneExtend returns the ATVV MIC_EXTEND command payload for ATVV >= v1.0, or nil for older versions.
func MicrophoneExtend(version uint16, sessionID byte) []byte {
	if version >= 0x0100 {
		return []byte{0x0E, sessionID}
	}
	return nil
}

// ControlKind identifies parsed ATVV control notification packet types.
type ControlKind uint8

const (
	ControlKindUnknown ControlKind = iota
	ControlKindCapabilities
	ControlKindRemoteMicOpen
	ControlKindStreamStart
	ControlKindStreamStop
	ControlKindAudioSync
)

// StopReason explains why a remote ended an ATVV audio stream.
type StopReason string

const (
	StopReasonRemoteRelease StopReason = "remote_release"
	StopReasonRemoteTimeout StopReason = "remote_timeout"
)

// Capabilities represents parsed ATVV 0x0B capabilities response fields.
type Capabilities struct {
	Version       uint16
	Codecs        byte
	Interaction   byte
	FrameSize     int
	SelectedCodec byte
	SampleRate    int
	SupportsAudio bool
}

// StreamStart represents parsed ATVV 0x04 audio start notification fields.
type StreamStart struct {
	Interaction byte
	Codec       byte
	SessionID   byte
}

// StreamStop represents parsed ATVV 0x00 audio stop notification fields.
type StreamStop struct {
	Reason StopReason
}

// AudioSync represents parsed ATVV 0x0A ADPCM decoder synchronization fields.
type AudioSync struct {
	Predictor int16
	StepIndex int
}

// ControlPacket holds a decoded ATVV control characteristic notification.
type ControlPacket struct {
	Kind         ControlKind
	Opcode       byte
	Capabilities *Capabilities
	StreamStart  *StreamStart
	StreamStop   *StreamStop
	AudioSync    *AudioSync
}

var errEmptyPacket = errors.New("atvv: empty control packet")

// ParseControlPacket parses an ATVV notification packet received on ControlCharUUID.
func ParseControlPacket(data []byte) (ControlPacket, error) {
	if len(data) == 0 {
		return ControlPacket{}, errEmptyPacket
	}

	op := data[0]
	switch op {
	case 0x0B:
		if len(data) < 4 {
			return ControlPacket{}, fmt.Errorf("atvv: capabilities packet too short (%d bytes)", len(data))
		}
		version := binary.BigEndian.Uint16(data[1:3])
		codecs := data[3]
		var interaction byte
		if len(data) >= 5 {
			interaction = data[4]
		}
		frameSize := DefaultFrameSize
		if len(data) >= 7 {
			if fs := int(binary.BigEndian.Uint16(data[5:7])); fs > 0 {
				frameSize = fs
			}
		}
		selectedCodec := CodecADPCM8K
		sampleRate := 8000
		supportsAudio := false
		if codecs&CodecADPCM16K != 0 {
			selectedCodec = CodecADPCM16K
			sampleRate = 16000
			supportsAudio = true
		}
		return ControlPacket{
			Kind:   ControlKindCapabilities,
			Opcode: op,
			Capabilities: &Capabilities{
				Version:       version,
				Codecs:        codecs,
				Interaction:   interaction,
				FrameSize:     frameSize,
				SelectedCodec: selectedCodec,
				SampleRate:    sampleRate,
				SupportsAudio: supportsAudio,
			},
		}, nil

	case 0x08:
		return ControlPacket{
			Kind:   ControlKindRemoteMicOpen,
			Opcode: op,
		}, nil

	case 0x04:
		start := &StreamStart{}
		switch {
		case len(data) >= 4:
			start.Interaction = data[1]
			start.Codec = data[2]
			start.SessionID = data[3]
		case len(data) == 3:
			start.Interaction = data[1]
			start.Codec = data[2]
		case len(data) == 2:
			start.Codec = data[1]
		}
		return ControlPacket{
			Kind:        ControlKindStreamStart,
			Opcode:      op,
			StreamStart: start,
		}, nil

	case 0x00:
		reason := StopReasonRemoteRelease
		if len(data) >= 2 && data[1] == 0x08 {
			reason = StopReasonRemoteTimeout
		}
		return ControlPacket{
			Kind:   ControlKindStreamStop,
			Opcode: op,
			StreamStop: &StreamStop{
				Reason: reason,
			},
		}, nil

	case 0x0A:
		if len(data) < 7 {
			return ControlPacket{}, fmt.Errorf("atvv: audio sync packet too short (%d bytes)", len(data))
		}
		predictor := int16(binary.BigEndian.Uint16(data[4:6]))
		stepIndex := int(data[6])
		return ControlPacket{
			Kind:   ControlKindAudioSync,
			Opcode: op,
			AudioSync: &AudioSync{
				Predictor: predictor,
				StepIndex: stepIndex,
			},
		}, nil

	default:
		return ControlPacket{
			Kind:   ControlKindUnknown,
			Opcode: op,
		}, nil
	}
}

// PowerState represents the power/charging state decoded from GATT Battery Level Status (0x2BED).
type PowerState string

const (
	PowerStateUnknown       PowerState = "unknown"
	PowerStateOnBattery     PowerState = "on_battery"
	PowerStateExternalPower PowerState = "external_power"
	PowerStateCharging      PowerState = "charging"
)

// BatteryLevelStatus holds decoded fields from GATT characteristic 0x2BED.
type BatteryLevelStatus struct {
	PowerState      PowerState
	BatteryPresent  bool
	WiredExternal   bool
	WirelessExternal bool
	HasBatteryLevel bool
	BatteryLevel    uint8
}

// DecodeBatteryLevelStatus parses a GATT Battery Level Status (0x2BED) notification payload.
// Format: Byte 0 = Flags, Bytes 1..2 = Power State (uint16 little-endian).
func DecodeBatteryLevelStatus(data []byte) BatteryLevelStatus {
	if len(data) < 3 {
		return BatteryLevelStatus{PowerState: PowerStateUnknown}
	}

	flags := data[0]
	powerState := binary.LittleEndian.Uint16(data[1:3])

	batteryPresent := (powerState & 0x01) != 0
	wired := ((powerState >> 1) & 0x03) == 0x01
	wireless := ((powerState >> 3) & 0x03) == 0x01
	chargeState := (powerState >> 5) & 0x03

	state := PowerStateUnknown
	switch {
	case chargeState == 0x01:
		state = PowerStateCharging
	case wired || wireless:
		state = PowerStateExternalPower
	case batteryPresent:
		state = PowerStateOnBattery
	}

	out := BatteryLevelStatus{
		PowerState:       state,
		BatteryPresent:   batteryPresent,
		WiredExternal:    wired,
		WirelessExternal: wireless,
	}

	idx := 3
	if flags&0x01 != 0 {
		idx += 2
	}
	if flags&0x02 != 0 && len(data) > idx {
		out.HasBatteryLevel = true
		out.BatteryLevel = data[idx]
	}
	return out
}

// RemoteModel identifies supported Xiaomi remote hardware revisions.
type RemoteModel string

const (
	ModelUnknown RemoteModel = "Unknown"
	ModelRC001   RemoteModel = "RC001"
	ModelRC003   RemoteModel = "RC003"
)

// ModelFromDIS maps a Device Information Service Model Number (0x2A24) string
// to a known remote model and indicates whether ADPCM low-nibble-first decoding is needed.
func ModelFromDIS(disModel string) (model RemoteModel, lowNibbleFirst bool) {
	upper := strings.ToUpper(strings.TrimSpace(disModel))
	lowNibbleFirst = strings.Contains(upper, "ARN9")
	switch {
	case strings.Contains(upper, "RC003"):
		return ModelRC003, lowNibbleFirst
	case strings.Contains(upper, "RC001"):
		return ModelRC001, lowNibbleFirst
	default:
		return ModelUnknown, lowNibbleFirst
	}
}

var adoptedAdvertisedNames = []string{
	"mi rc",
	"xiaomi bluetooth remote 2",
	"xiaomi bluetooth remote 2 pro",
	"小米蓝牙语音遥控器",
	"小米蓝牙遥控器2",
	"小米蓝牙遥控器2 pro",
	"arn9",
}

var foreignProductNames = []string{
	"chromecast",
	"chromecast remote",
	"chromecast 遥控器",
	"remote g10",
	"remoteg10",
	"g10",
}

// IsForeignProduct returns true if the advertised device name matches a known non-Xiaomi remote.
func IsForeignProduct(name string) bool {
	norm := normalizeDeviceName(name)
	if norm == "" {
		return false
	}
	for _, foreign := range foreignProductNames {
		if norm == foreign || strings.Contains(norm, foreign) {
			return true
		}
	}
	return false
}

// IsAdoptedAdvertisedName returns true if the advertised BLE name belongs to a supported Xiaomi remote
// and is not rejected as a foreign product.
func IsAdoptedAdvertisedName(name string) bool {
	norm := normalizeDeviceName(name)
	if norm == "" || IsForeignProduct(norm) {
		return false
	}
	for _, adopted := range adoptedAdvertisedNames {
		if norm == adopted || strings.Contains(norm, adopted) {
			return true
		}
	}
	return false
}

func normalizeDeviceName(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(name)), " "))
}
