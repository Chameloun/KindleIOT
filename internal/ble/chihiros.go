package ble

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// ChihirosUARTServiceUUID is the Nordic UART Service UUID used by Chihiros BLE LEDs.
	ChihirosUARTServiceUUID = "6E400001-B5A3-F393-E0A9-E50E24DCCA9E"
	// ChihirosUARTRXUUID is the Nordic UART RX characteristic (write commands to device).
	ChihirosUARTRXUUID = "6E400002-B5A3-F393-E0A9-E50E24DCCA9E"
	// ChihirosUARTTXUUID is the Nordic UART TX characteristic (notifications from device).
	ChihirosUARTTXUUID = "6E400003-B5A3-F393-E0A9-E50E24DCCA9E"
	// ChihirosHM10RXUUID is the legacy HM-10 UART characteristic used by older Chihiros hardware.
	ChihirosHM10RXUUID = "0000FFE1-0000-1000-8000-00805F9B34FB"

	chihirosReservedByte byte = 0x5A
)

// ChihirosMsgSeq generates 16-bit Chihiros message IDs while skipping reserved byte 0x5A.
type ChihirosMsgSeq struct {
	hi byte
	lo byte
}

// Next returns the next valid 2-byte message ID.
func (s *ChihirosMsgSeq) Next() [2]byte {
	for {
		if s.hi == 0xFF && s.lo == 0xFF {
			s.hi, s.lo = 0, 1
		} else if s.lo == 0xFF {
			s.hi++
			s.lo = 0
		} else {
			s.lo++
		}
		if s.hi != chihirosReservedByte && s.lo != chihirosReservedByte {
			return [2]byte{s.hi, s.lo}
		}
	}
}

// ChihirosChecksum computes the cumulative XOR checksum over frame[1:].
func ChihirosChecksum(frame []byte) byte {
	var cs byte
	for i := 1; i < len(frame); i++ {
		cs ^= frame[i]
	}
	return cs
}

// EncodeChihirosCommand builds a wire frame: [cmdID, 1, len(params)+5, msgHi, msgLo, mode, params..., checksum].
func EncodeChihirosCommand(cmdID, mode byte, msgID [2]byte, params []byte) []byte {
	if msgID[0] == chihirosReservedByte || msgID[1] == chihirosReservedByte {
		seq := ChihirosMsgSeq{hi: msgID[0], lo: msgID[1]}
		msgID = seq.Next()
	}
	out := make([]byte, 0, 7+len(params))
	out = append(out, cmdID, 1, byte(len(params)+5), msgID[0], msgID[1], mode)
	out = append(out, params...)
	out = append(out, ChihirosChecksum(out))
	return out
}

// ChihirosAuthCommand creates the startup auth/info prelude command (0x5A, mode 4).
func ChihirosAuthCommand(msgID [2]byte) []byte {
	return EncodeChihirosCommand(90, 4, msgID, []byte{1})
}

// ChihirosSetTimeCommand creates the RTC time sync command (0x5A, mode 9).
func ChihirosSetTimeCommand(msgID [2]byte, t time.Time) []byte {
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7 // ISO weekday: Mon=1 .. Sun=7
	}
	yr := t.Year() - 2000
	if yr < 0 {
		yr = 0
	}
	params := []byte{
		byte(yr),
		byte(t.Month()),
		byte(wd),
		byte(t.Hour()),
		byte(t.Minute()),
		byte(t.Second()),
	}
	return EncodeChihirosCommand(90, 9, msgID, params)
}

// ChihirosSetBrightnessCommand sets one channel's manual brightness (0..100).
func ChihirosSetBrightnessCommand(msgID [2]byte, channel byte, level int) []byte {
	if level < 0 {
		level = 0
	} else if level > 100 {
		level = 100
	}
	return EncodeChihirosCommand(90, 7, msgID, []byte{channel, byte(level)})
}

// ChihirosSwitchToManualCommand switches the controller to manual mode.
func ChihirosSwitchToManualCommand(msgID [2]byte) []byte {
	return EncodeChihirosCommand(90, 5, msgID, []byte{11, 255, 255})
}

// ChihirosSwitchToSceneCommand selects the scene-based auto schedule controller.
func ChihirosSwitchToSceneCommand(msgID [2]byte) []byte {
	return EncodeChihirosCommand(90, 5, msgID, []byte{18, 255, 255})
}

// ChihirosSwitchToAutoCommand selects the custom-curve auto controller.
func ChihirosSwitchToAutoCommand(msgID [2]byte) []byte {
	return EncodeChihirosCommand(90, 5, msgID, []byte{3, 255, 255})
}

// ChihirosResetSceneSettingsCommand clears stored quick scenes (resetLedQuick).
func ChihirosResetSceneSettingsCommand(msgID [2]byte) []byte {
	return EncodeChihirosCommand(90, 5, msgID, []byte{0x28, 255, 255})
}

// ChihirosResetAutoSettingsCommand resets auto settings.
func ChihirosResetAutoSettingsCommand(msgID [2]byte) []byte {
	return EncodeChihirosCommand(90, 5, msgID, []byte{5, 255, 255})
}

// ChihirosAddAutoSettingCommand encodes one daily scene period (sunrise..sunset, ramp, weekdays bitmask, channel levels).
func ChihirosAddAutoSettingCommand(msgID [2]byte, srH, srM, ssH, ssM, rampMin, weekdays byte, brightness []int) []byte {
	if ssH == 0 && ssM == 0 {
		ssH, ssM = 23, 59
	}
	if weekdays == 0 {
		weekdays = 0x7F
	}
	params := make([]byte, 14)
	for i := range params {
		params[i] = 255
	}
	params[0] = srH
	params[1] = srM
	params[2] = ssH
	params[3] = ssM
	params[4] = rampMin
	params[5] = weekdays
	for i := 0; i < len(brightness) && i < 8; i++ {
		lvl := brightness[i]
		if lvl < 0 {
			lvl = 0
		} else if lvl > 100 {
			lvl = 100
		}
		params[6+i] = byte(lvl)
	}
	return EncodeChihirosCommand(165, 25, msgID, params)
}

// ParseHHMM parses "HH:MM" into hour (0..23) and minute (0..59).
func ParseHHMM(s string) (byte, byte, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid HH:MM %q", s)
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("invalid HH:MM %q", s)
	}
	return byte(h), byte(m), nil
}

// NormalizeChihirosLevels expands or trims brightness levels to channelCount (1..4).
func NormalizeChihirosLevels(channelCount int, levels []int) []int {
	if channelCount <= 0 {
		channelCount = 1
	} else if channelCount > 4 {
		channelCount = 4
	}
	out := make([]int, channelCount)
	fallback := 0
	if len(levels) > 0 {
		fallback = levels[0]
	}
	for i := 0; i < channelCount; i++ {
		v := fallback
		if i < len(levels) {
			v = levels[i]
		}
		if v < 0 {
			v = 0
		} else if v > 100 {
			v = 100
		}
		out[i] = v
	}
	return out
}

// BuildChihirosManualBatch builds the GATT write sequence for setting manual channel brightness.
func BuildChihirosManualBatch(now time.Time, channelCount int, levels []int) [][]byte {
	var seq ChihirosMsgSeq
	norm := NormalizeChihirosLevels(channelCount, levels)
	frames := make([][]byte, 0, 3+len(norm))
	frames = append(frames,
		ChihirosAuthCommand(seq.Next()),
		ChihirosSetTimeCommand(seq.Next(), now),
		ChihirosSwitchToManualCommand(seq.Next()),
	)
	for ch, lvl := range norm {
		frames = append(frames, ChihirosSetBrightnessCommand(seq.Next(), byte(ch), lvl))
	}
	return frames
}

// BuildChihirosAutoModeBatch builds the GATT write sequence to sync RTC and switch to scene/auto mode.
func BuildChihirosAutoModeBatch(now time.Time) [][]byte {
	var seq ChihirosMsgSeq
	return [][]byte{
		ChihirosAuthCommand(seq.Next()),
		ChihirosSetTimeCommand(seq.Next(), now),
		ChihirosSwitchToSceneCommand(seq.Next()),
	}
}

// BuildChihirosScheduleBatch builds the GATT write sequence to sync RTC, reset scenes, add one daily schedule, and enable auto mode.
func BuildChihirosScheduleBatch(now time.Time, srH, srM, ssH, ssM, rampMin, weekdays byte, channelCount int, levels []int) [][]byte {
	var seq ChihirosMsgSeq
	norm := NormalizeChihirosLevels(channelCount, levels)
	return [][]byte{
		ChihirosAuthCommand(seq.Next()),
		ChihirosSetTimeCommand(seq.Next(), now),
		ChihirosResetSceneSettingsCommand(seq.Next()),
		ChihirosSwitchToSceneCommand(seq.Next()),
		ChihirosAddAutoSettingCommand(seq.Next(), srH, srM, ssH, ssM, rampMin, weekdays, norm),
	}
}
