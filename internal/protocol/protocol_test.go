package protocol

import (
	"encoding/hex"
	"reflect"
	"testing"
)

// Reports read from a real wheel on RC.26.1.1 (trailing zeros left out).
func captured(t *testing.T) map[byte][]byte {
	t.Helper()
	out := map[byte][]byte{}
	for _, s := range []string{
		"21007d64000a010000056432" + "0a0002ffff0f",
		"a100010101010000000000000101010101010101010101010101010101010101010101010101010101010101" + "00000a02",
		"a2000000000000ff7fff7fff7f323232000000646464000000",
		"2284030500320064001946016464640000",
	} {
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		r := make([]byte, ReportSize)
		copy(r, b)
		out[b[0]] = r
	}
	return out
}

func TestDecodeRealWheel(t *testing.T) {
	s, err := Decode(captured(t))
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string][]int{
		"motion_range": {900}, "static_damping": {5}, "soft_stop_damping": {50}, "total_strength": {100},
		"integrated_spring": {0}, "soft_stop_range": {25}, "soft_stop_strength": {70}, "game_constant_direction": {1},
		"dynamic_damping": {0}, "game_constant": {100},
		"encoder_cpr": {32000}, "i_gain": {100}, "p_gain": {10}, "force_enabled": {1}, "calibration_strength": {5},
		"calibration_speed": {100}, "power_limit": {50}, "braking_limit": {10}, "speed_buffer": {2},
		"encoder_direction": {-1}, "force_direction": {-1}, "pole_pairs": {15}, "current_sense_gain": {0},
		"pin_mode": {1, 1, 1, 1, 0, 0, 0, 0, 0, 0}, "spi_latch_delay": {10}, "spi_clock_pulse": {2},
		"axis_min": {0, 0, 0}, "axis_max": {32767, 32767, 32767}, "axis_smoothing": {50, 50, 50}, "axis_button_high": {100, 100, 100},
	} {
		if !reflect.DeepEqual(s[key], want) {
			t.Errorf("%s = %v, want %v", key, s[key], want)
		}
	}
	// Every value a real wheel uses must pass our own limits.
	for _, f := range Fields {
		for i, v := range s[f.Key] {
			if err := f.Check(i, v); err != nil {
				t.Errorf("real value rejected: %v", err)
			}
		}
	}
	delete(captured(t), ReportADC)
	if _, err := Decode(map[byte][]byte{}); err == nil {
		t.Error("missing reports accepted")
	}
}

func TestEncodeSetting(t *testing.T) {
	for _, c := range []struct {
		key          string
		index, value int
		want         string
	}{
		{"motion_range", 0, 900, "a314050084030000"},
		{"force_direction", 0, -1, "a3141600ff000000"},
		{"button_mode", 31, 2, "a3141d1f02000000"},
		{"axis_max", 2, 32767, "a3142302ff7f0000"},
		{"power_limit", 0, 50, "a314110032000000"},
	} {
		f, ok := Lookup(c.key)
		if !ok {
			t.Fatal(c.key)
		}
		r, err := EncodeSetting(f, c.index, c.value)
		if err != nil || len(r) != ReportSize || hex.EncodeToString(r[:8]) != c.want {
			t.Errorf("%s: %x %v, want %s", c.key, r[:8], err, c.want)
		}
	}
	for _, c := range []struct {
		key          string
		index, value int
	}{
		{"motion_range", 0, 1081}, {"motion_range", 0, 0}, {"power_limit", 0, 101}, {"power_limit", 0, -1},
		{"power_limit", 1, 50}, {"force_direction", 0, 0}, {"button_mode", 32, 1}, {"button_mode", 0, 3}, {"pin_mode", -1, 1},
	} {
		f, _ := Lookup(c.key)
		if _, err := EncodeSetting(f, c.index, c.value); err == nil {
			t.Errorf("%s[%d] = %d accepted", c.key, c.index, c.value)
		}
	}
}

func TestParse(t *testing.T) {
	b, _ := hex.DecodeString("a3011a01010157ff18fc")
	s, ok := ParseState(b)
	if !ok || s.Version.String() != "RC.26.1.1" || !s.Version.Supported() || s.Position != -0.0169 || s.Torque != -0.1 {
		t.Fatalf("%+v %v", s, ok)
	}
	if (Version{1, 24, 1, 5}).Supported() || (Version{1, 26, 2, 0}).Supported() {
		t.Error("unknown layouts reported as supported")
	}
	if _, ok := ParseState([]byte{0xA3, 1}); ok {
		t.Error("short state accepted")
	}
	if b, ok := ParseButtons([]byte{1, 5, 0, 0, 0, 0, 0, 0, 0x80}); !ok || b != 1<<63|5 {
		t.Errorf("buttons %x %v", b, ok)
	}
}
