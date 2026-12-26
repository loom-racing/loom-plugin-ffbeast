package main

import (
	"strings"
	"testing"
)

func (f *fakeWheel) get(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings[key][0]
}

func TestEmergencyStop(t *testing.T) {
	f := newFake()
	f.settings["total_strength"][0] = 80
	r := newRig(t, f)
	off := func() {
		t.Helper()
		if p, s := f.get("power_limit"), f.get("total_strength"); p != 0 || s != 0 || !r.w.view().Stopped {
			t.Fatalf("not stopped: power %d, strength %d", p, s)
		}
	}
	r.ok("/set", `{"key":"pole_pairs","value":7,"motor":true}`)
	r.ok("/test/start", `{"kind":"spring","strength":10}`)

	// It must not wait for an operation that is under way.
	r.w.opMu.Lock()
	r.ok("/stop", `{}`)
	r.w.opMu.Unlock()
	off()
	if _, n := f.counts(); n != 0 {
		t.Fatal("test force still running")
	}
	r.ok("/stop", `{}`) // again: must not forget the old power limit

	r.fails("/set", `{"key":"power_limit","value":50}`, "stopped")
	r.fails("/set", `{"key":"total_strength","value":50}`, "stopped")
	r.fails("/save", `{}`, "stopped")
	r.fails("/presets/save", `{"name":"x"}`, "stopped")
	r.fails("/test/start", `{"kind":"left","strength":10}`, "stopped")
	off()

	// The wrong setting can be fixed with the motor off.
	r.ok("/undo", `{}`)
	off()
	if v := r.w.view(); f.get("pole_pairs") != 1 || len(v.Unsaved) != 0 || v.Power != 50 {
		t.Fatalf("%+v", v)
	}

	r.ok("/resume", `{}`)
	if f.get("power_limit") != 10 || f.get("total_strength") != 80 || r.w.view().Stopped {
		t.Fatal("gentle resume")
	}
	r.fails("/resume", `{"full":true}`, "isn't stopped")
	r.ok("/undo", `{}`)
	r.ok("/stop", `{}`)
	r.ok("/resume", `{"full":true}`)
	if f.get("power_limit") != 50 {
		t.Fatal("full resume")
	}
}

func TestEmergencyStopNotConfirmed(t *testing.T) {
	f := newFake()
	f.ignore = 17 // power limit
	r := newRig(t, f)
	r.fails("/stop", `{}`, "power supply")
	f.unplug()
	r.host.WaitFor(t, func() bool { return !r.w.view().Connected })
	r.fails("/stop", `{}`, "power supply")
}

func TestEmergencyStopReconnect(t *testing.T) {
	for _, power := range []int{0, 50} { // 0: only USB dropped; 50: power cycled
		f := newFake()
		r := newRig(t, f)
		r.ok("/stop", `{}`)
		f.unplug()
		r.host.WaitFor(t, func() bool { return !r.w.view().Connected })
		back := newFake()
		back.settings["power_limit"][0] = power
		r.plug(back)
		r.host.WaitFor(t, func() bool { return r.w.view().Connected })
		v := r.w.view()
		if v.Stopped != (power == 0) || strings.Join(v.Unsaved, "") != "" {
			t.Fatalf("power %d: %+v", power, v)
		}
		if v.Stopped {
			r.ok("/resume", `{"full":true}`)
			if back.get("power_limit") != 50 {
				t.Fatal("old power limit lost")
			}
		}
	}
}

func TestDirections(t *testing.T) {
	f := newFake()
	r := newRig(t, f)
	are := func(encoder, force int) {
		t.Helper()
		if e, g := f.get("encoder_direction"), f.get("force_direction"); e != encoder || g != force {
			t.Fatalf("directions %d %d, want %d %d", e, g, encoder, force)
		}
	}
	r.fails("/reverse-steering", `{}`, "stop the motor")
	r.fails("/set", `{"key":"force_direction","value":-1,"motor":true}`, "stop the motor")
	r.fails("/set", `{"key":"encoder_direction","value":-1,"motor":true}`, "Reverse steering")
	are(1, 1)

	r.ok("/stop", `{}`)
	r.fails("/set", `{"key":"encoder_direction","value":-1,"motor":true}`, "Reverse steering")
	r.ok("/reverse-steering", `{}`)
	are(-1, -1)
	r.ok("/set", `{"key":"force_direction","value":1}`)
	are(-1, 1)
	r.ok("/reverse-steering", `{}`) // flips, so a mismatch isn't hidden
	are(1, -1)

	// Undo would change a direction, so it needs the motor off as well.
	r.ok("/resume", `{}`)
	r.fails("/undo", `{}`, "stop the motor")
	are(1, -1)
	r.ok("/stop", `{}`)
	r.ok("/undo", `{}`)
	are(1, 1)
}

// loom restarted while the motor was stopped.
func TestStartsStopped(t *testing.T) {
	f := newFake()
	f.settings["power_limit"][0], f.settings["total_strength"][0] = 0, 0
	r := newRig(t, f)
	if v := r.w.view(); !v.Stopped || v.Power != 10 {
		t.Fatalf("%+v", v)
	}
	r.fails("/save", `{}`, "stopped")
	r.ok("/resume", `{}`)
	if f.get("power_limit") != 10 || f.get("total_strength") != 100 {
		t.Fatal("resume")
	}
}
