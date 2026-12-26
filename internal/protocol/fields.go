package protocol

import (
	"fmt"
	"slices"
)

// Kind is a setting's type on the wire.
type Kind int

const (
	U8 Kind = iota
	I8
	U16
)

// Group is the page section (and rules) a setting belongs to.
type Group string

const (
	Effects Group = "effects" // how the wheel feels; saved in presets
	Inputs  Group = "inputs"  // pins, buttons and analog axes
	Motor   Group = "motor"   // depends on the motor, encoder and power supply
)

// Option is one choice of a setting that isn't a plain number.
type Option struct {
	Value int    `json:"value"`
	Label string `json:"label"`
}

// Field describes one setting: where it is in the wheel's reports, how it
// is written, and what values make sense.
type Field struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Help   string `json:"help,omitempty"`
	Unit   string `json:"unit,omitempty"`
	Group  Group  `json:"group"`
	Min    int    `json:"min"`
	Max    int    `json:"max"`
	Count  int    `json:"count"`  // more than 1: one value per pin, button or axis
	Reboot bool   `json:"reboot"` // works only after saving and rebooting

	Options []Option `json:"options,omitempty"`

	id     byte // SettingsFieldEnum
	kind   Kind
	report byte
	offset int // after the report id
}

// Check reports whether index and value are allowed.
func (f Field) Check(index, value int) error {
	if index < 0 || index >= f.Count {
		return fmt.Errorf("%s has no number %d", f.Label, index+1)
	}
	if f.Options != nil {
		if !slices.ContainsFunc(f.Options, func(o Option) bool { return o.Value == value }) {
			return fmt.Errorf("%s: %d is not one of the choices", f.Label, value)
		}
		return nil
	}
	if value < f.Min || value > f.Max {
		return fmt.Errorf("%s must be between %d and %d%s", f.Label, f.Min, f.Max, f.Unit)
	}
	return nil
}

var (
	offOn     = []Option{{0, "Off"}, {1, "On"}}
	direction = []Option{{1, "Normal"}, {-1, "Inverted"}}
	pinModes  = []Option{
		{0, "Disabled"}, {1, "Button"}, {2, "Analog"}, {3, "SPI CS"}, {4, "SPI SCK"}, {5, "SPI MISO"},
		{6, "Enable effects switch"}, {7, "Reset center button"}, {8, "Braking PWM"}, {9, "Effect LED"}, {10, "Reboot button"},
	}
)

// Fields lists every setting in page order. Limits are those of FFBeast's
// Windows app RC.26.1.1.
var Fields = []Field{
	{Key: "motion_range", Label: "Rotation", Unit: "°", Group: Effects, Min: 10, Max: 1080, id: 5, kind: U16, report: ReportEffects, offset: 0},
	{Key: "total_strength", Label: "Total strength", Unit: "%", Group: Effects, Max: 100, id: 4, report: ReportEffects, offset: 6},
	{Key: "integrated_spring", Label: "Centering spring", Help: "Always on, also outside games.", Unit: "%", Group: Effects, Max: 100, id: 43, report: ReportEffects, offset: 7},
	{Key: "static_damping", Label: "Static damping", Help: "Constant resistance to turning.", Unit: "%", Group: Effects, Max: 100, id: 8, kind: U16, report: ReportEffects, offset: 2},
	{Key: "dynamic_damping", Label: "Dynamic damping", Help: "Resistance that follows the overall force.", Unit: "%", Group: Effects, Max: 100, id: 10, kind: U16, report: ReportEffects, offset: 14},
	{Key: "soft_stop_strength", Label: "Soft stop strength", Help: "Force at the ends of the rotation.", Unit: "%", Group: Effects, Max: 100, id: 6, report: ReportEffects, offset: 9},
	{Key: "soft_stop_range", Label: "Soft stop range", Help: "How far the stop takes to build up. Raise it if the stop is springy.", Unit: "°", Group: Effects, Min: 1, Max: 45, id: 7, report: ReportEffects, offset: 8},
	{Key: "soft_stop_damping", Label: "Soft stop damping", Unit: "%", Group: Effects, Max: 100, id: 9, kind: U16, report: ReportEffects, offset: 4},
	{Key: "game_constant", Label: "Constant force", Help: "Most games send steering forces this way.", Unit: "%", Group: Effects, Max: 100, id: 2, report: ReportEffects, offset: 12},
	{Key: "game_periodic", Label: "Vibrations", Unit: "%", Group: Effects, Max: 100, id: 3, report: ReportEffects, offset: 13},
	{Key: "game_spring", Label: "Spring", Unit: "%", Group: Effects, Max: 100, id: 1, report: ReportEffects, offset: 11},
	{Key: "game_constant_direction", Label: "Constant force direction", Help: "For games whose forces push the wrong way while the steering and soft stop are right.", Group: Effects, Options: direction, id: 0, kind: I8, report: ReportEffects, offset: 10},

	{Key: "pin_mode", Label: "Pin", Group: Inputs, Count: 10, Options: pinModes, Reboot: true, id: 28, report: ReportGPIO, offset: 1},
	{Key: "button_mode", Label: "Button", Group: Inputs, Count: 32, Options: []Option{{0, "Disabled"}, {1, "Normal"}, {2, "Inverted"}}, id: 29, report: ReportGPIO, offset: 11},
	{Key: "extension_mode", Label: "SPI extension", Group: Inputs, Options: []Option{{0, "Disabled"}, {1, "Custom"}}, id: 27, report: ReportGPIO, offset: 0},
	{Key: "spi_mode", Label: "SPI mode", Group: Inputs, Options: []Option{{0, "Mode 0"}, {1, "Mode 1"}, {2, "Mode 2"}, {3, "Mode 3"}}, id: 30, report: ReportGPIO, offset: 43},
	{Key: "spi_latch_mode", Label: "Latch mode", Group: Inputs, Options: []Option{{0, "Latch up"}, {1, "Latch down"}}, id: 31, report: ReportGPIO, offset: 44},
	{Key: "spi_latch_delay", Label: "Latch delay", Unit: " µs", Group: Inputs, Min: 1, Max: 10, id: 32, report: ReportGPIO, offset: 45},
	{Key: "spi_clock_pulse", Label: "SCK pulse length", Unit: " µs", Group: Inputs, Min: 1, Max: 10, id: 33, report: ReportGPIO, offset: 46},
	{Key: "axis_min", Label: "Lower dead zone", Group: Inputs, Count: 3, Max: 32767, id: 34, kind: U16, report: ReportADC, offset: 0},
	{Key: "axis_max", Label: "Upper dead zone", Group: Inputs, Count: 3, Max: 32767, id: 35, kind: U16, report: ReportADC, offset: 6},
	{Key: "axis_smoothing", Label: "Smoothing", Unit: "%", Group: Inputs, Count: 3, Max: 100, id: 38, report: ReportADC, offset: 12},
	{Key: "axis_button_low", Label: "Low button at", Help: "0 turns it off.", Unit: "%", Group: Inputs, Count: 3, Max: 100, id: 36, report: ReportADC, offset: 15},
	{Key: "axis_button_high", Label: "High button at", Help: "100 turns it off.", Unit: "%", Group: Inputs, Count: 3, Max: 100, id: 37, report: ReportADC, offset: 18},
	{Key: "axis_invert", Label: "Invert", Group: Inputs, Count: 3, Options: offOn, id: 39, report: ReportADC, offset: 21},

	{Key: "power_limit", Label: "Power limit", Help: "Raise it 5–10 at a time and check that the power supply holds and the motor stays cool.", Unit: "%", Group: Motor, Max: 100, id: 17, report: ReportHardware, offset: 10},
	{Key: "braking_limit", Label: "Braking resistor limit", Help: "Raise it if the power supply cuts out when you turn quickly.", Unit: "%", Group: Motor, Max: 100, id: 18, report: ReportHardware, offset: 11},
	{Key: "force_enabled", Label: "Forces", Group: Motor, Options: offOn, Reboot: true, id: 11, report: ReportHardware, offset: 5},
	{Key: "encoder_cpr", Label: "Encoder CPR", Help: "From the encoder's datasheet.", Group: Motor, Min: 1, Max: 65535, id: 24, kind: U16, report: ReportHardware, offset: 0},
	{Key: "encoder_direction", Label: "Steering direction", Help: "Changed together with Force direction by Reverse steering.", Group: Motor, Options: direction, id: 21, kind: I8, report: ReportHardware, offset: 14},
	{Key: "force_direction", Label: "Force direction", Help: "For first setup: change it only if the soft stop pushes outwards. With the wrong one, the wheel can spin at full speed.", Group: Motor, Options: direction, id: 22, kind: I8, report: ReportHardware, offset: 15},
	{Key: "pole_pairs", Label: "Pole pairs", Help: "Motor magnets divided by 2.", Group: Motor, Min: 1, Max: 100, id: 23, report: ReportHardware, offset: 16},
	{Key: "p_gain", Label: "P gain", Group: Motor, Max: 100, id: 25, report: ReportHardware, offset: 4},
	{Key: "i_gain", Label: "I gain", Group: Motor, Max: 500, id: 26, kind: U16, report: ReportHardware, offset: 2},
	{Key: "current_sense_gain", Label: "Current sense gain", Group: Motor, Options: []Option{{0, "80 V/V"}, {1, "40 V/V"}, {2, "20 V/V"}, {3, "10 V/V"}}, Reboot: true, id: 13, report: ReportHardware, offset: 7},
	{Key: "calibration_strength", Label: "Calibration strength", Help: "Power used to move the wheel at startup.", Unit: "%", Group: Motor, Max: 100, id: 15, report: ReportHardware, offset: 8},
	{Key: "calibration_speed", Label: "Calibration speed", Unit: "%", Group: Motor, Max: 100, id: 16, report: ReportHardware, offset: 9},
	{Key: "position_smoothing", Label: "Position smoothing", Help: "Keep it at 0 unless the position is noisy.", Unit: "%", Group: Motor, Max: 100, id: 19, report: ReportHardware, offset: 12},
	{Key: "speed_buffer", Label: "Speed sample buffer", Help: "Raise it if damping feels noisy with a low CPR encoder.", Group: Motor, Min: 2, Max: 32, id: 20, report: ReportHardware, offset: 13},
	{Key: "debug_forces", Label: "Show forces as axes", Help: "Sends the calculated forces on the joystick's slider axes.", Group: Motor, Options: offOn, id: 12, report: ReportHardware, offset: 6},
}

var byKey = map[string]Field{}

func init() {
	for i := range Fields {
		if Fields[i].Count == 0 {
			Fields[i].Count = 1
		}
		byKey[Fields[i].Key] = Fields[i]
	}
}

// Lookup finds a setting by key.
func Lookup(key string) (Field, bool) {
	f, ok := byKey[key]
	return f, ok
}
