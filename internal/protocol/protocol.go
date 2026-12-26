// Package protocol encodes and decodes the FFBeast wheel's vendor HID
// reports. It does no I/O.
//
// The layout follows FFBeast's published C++ API (wheel_api.h, RC.26.1.1)
// and https://ffbeast.github.io/docs/en/wheel_programming.html. Settings are
// read as feature reports and written one at a time in an output report.
package protocol

import (
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
)

const (
	VendorID  = 0x045B
	ProductID = 0x59D7
)

// ReportSize is every vendor report's size, including the report id.
const ReportSize = 65

// Report ids. 0x25 is left out on purpose: it holds the licence key.
const (
	ReportHardware = 0x21
	ReportEffects  = 0x22
	ReportGPIO     = 0xA1
	ReportADC      = 0xA2
	ReportGeneric  = 0xA3 // state in, commands out
)

// SettingsReports are the feature reports that hold settings.
var SettingsReports = []byte{ReportEffects, ReportHardware, ReportGPIO, ReportADC}

// Commands.
const (
	CommandReboot      = 0x01 // drops unsaved settings
	CommandSave        = 0x02 // saves the settings and reboots
	CommandResetCenter = 0x04

	dataSetting = 0x14
)

// Settings holds every setting's value(s) by Field.Key.
type Settings map[string][]int

func (s Settings) Clone() Settings {
	out := maps.Clone(s)
	for k, v := range out {
		out[k] = slices.Clone(v)
	}
	return out
}

// Decode reads the settings from feature reports (by report id, each
// starting with its id).
func Decode(reports map[byte][]byte) (Settings, error) {
	s := Settings{}
	for _, f := range Fields {
		r := reports[f.report]
		if len(r) < ReportSize || r[0] != f.report {
			return nil, fmt.Errorf("settings report 0x%02X is missing or too short", f.report)
		}
		vals := make([]int, f.Count)
		for i := range vals {
			switch b := r[1+f.offset:]; f.kind {
			case U16:
				vals[i] = int(binary.LittleEndian.Uint16(b[2*i:]))
			case I8:
				vals[i] = int(int8(b[i]))
			default:
				vals[i] = int(b[i])
			}
		}
		s[f.Key] = vals
	}
	return s, nil
}

// EncodeSetting builds the report that changes one setting.
func EncodeSetting(f Field, index, value int) ([]byte, error) {
	if err := f.Check(index, value); err != nil {
		return nil, err
	}
	r := Command(dataSetting)
	r[2], r[3] = f.id, byte(index)
	if f.kind == U16 {
		binary.LittleEndian.PutUint16(r[4:], uint16(value))
	} else {
		r[4] = byte(int8(value))
		if f.kind == U8 {
			r[4] = byte(value)
		}
	}
	return r, nil
}

// Command builds a command report.
func Command(c byte) []byte {
	r := make([]byte, ReportSize)
	r[0], r[1] = ReportGeneric, c
	return r
}

// Version is a firmware version such as RC.26.1.1.
type Version struct{ Type, Major, Minor, Patch byte }

func (v Version) String() string {
	t := "v"
	if v.Type == 1 {
		t = "RC."
	}
	return fmt.Sprintf("%s%d.%d.%d", t, v.Major, v.Minor, v.Patch)
}

// Supported reports whether the settings layout is known for this version.
// FFBeast raises the minor number when the companion app has to change.
func (v Version) Supported() bool { return v.Major == 26 && v.Minor == 1 }

// State is the wheel's live state, sent about 500 times a second.
type State struct {
	Version  Version
	Position float64 // -1..1 over the rotation range
	Torque   float64 // -1..1
}

// ParseState reads a state report.
func ParseState(r []byte) (State, bool) {
	if len(r) < 10 || r[0] != ReportGeneric {
		return State{}, false
	}
	i16 := func(o int) float64 { return float64(int16(binary.LittleEndian.Uint16(r[o:]))) / 10000 }
	return State{Version: Version{r[1], r[2], r[3], r[4]}, Position: i16(6), Torque: i16(8)}, true
}

// ParseButtons reads the pressed buttons (bit 0 = button 1) from the
// joystick interface's input report.
func ParseButtons(r []byte) (uint64, bool) {
	if len(r) < 9 || r[0] != 0x01 {
		return 0, false
	}
	return binary.LittleEndian.Uint64(r[1:]), true
}
