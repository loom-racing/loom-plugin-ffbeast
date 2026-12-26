package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/loom-racing/loom-plugin-ffbeast/internal/protocol"
)

// stopKeys are the settings the emergency stop sets to 0. The power limit is
// enough by itself; total strength is there in case it isn't.
var stopKeys = []string{"power_limit", "total_strength"}

// gentlePower is the power limit offered when turning the motor back on.
const gentlePower = 10

var (
	errStopped    = errors.New("the motor is stopped; turn it back on first")
	errStopFailed = errors.New("couldn't stop the motor: turn off the wheel's power supply now")
)

func isStopKey(key string) bool { return key == stopKeys[0] || key == stopKeys[1] }

// send writes a report. power marks reports that would give the motor power
// again or store the stopped state; they are refused while it is stopped.
func (w *wheel) send(hw hardware, report []byte, power bool) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	w.mu.Lock()
	stopped := w.stopped
	w.mu.Unlock()
	if stopped && power {
		return errStopped
	}
	if err := hw.Write(report); err != nil {
		return fmt.Errorf("couldn't write to the wheel: %w", err)
	}
	return nil
}

// emergencyStop takes the motor's power away. It doesn't wait for opMu, so
// it works in the middle of any other operation, and can be repeated.
func (w *wheel) emergencyStop() error {
	w.writeMu.Lock()
	w.mu.Lock()
	hw := w.hw
	if hw == nil || (!w.version.Supported() && !w.confirmed) {
		w.mu.Unlock()
		w.writeMu.Unlock()
		return errStopFailed
	}
	w.stopped = true
	if w.restore == nil {
		w.restore = map[string]int{}
	}
	for _, k := range stopKeys {
		if v := w.settings[k][0]; v != 0 {
			w.restore[k] = v
		}
	}
	w.changedLocked()
	w.mu.Unlock()
	var errs error
	for _, k := range stopKeys {
		f, _ := protocol.Lookup(k)
		r, err := protocol.EncodeSetting(f, 0, 0)
		if err == nil {
			err = hw.Write(r)
		}
		errs = errors.Join(errs, err)
	}
	w.writeMu.Unlock()
	w.tester.Stop()
	w.log.Warn("emergency stop", "err", errs)

	for try := range readBackTries {
		if try > 0 {
			time.Sleep(20 * time.Millisecond)
		}
		got, err := hw.ReadSettings()
		if err != nil {
			continue
		}
		w.mu.Lock()
		if w.hw == hw {
			w.settings = got
			w.changedLocked()
		}
		w.mu.Unlock()
		if isOff(got) {
			return nil
		}
	}
	return errStopFailed
}

func isOff(s protocol.Settings) bool {
	return s[stopKeys[0]][0] == 0 && s[stopKeys[1]][0] == 0
}

// resume gives the motor power again: as before the stop, or gently.
func (w *wheel) resume(full bool) error {
	w.opMu.Lock()
	defer w.opMu.Unlock()
	w.mu.Lock()
	if !w.stopped || w.hw == nil {
		w.mu.Unlock()
		return errors.New("the motor isn't stopped")
	}
	var changes []change
	for _, k := range []string{"total_strength", "power_limit"} { // power last
		f, _ := protocol.Lookup(k)
		v := w.restore[k]
		if k == "power_limit" && !full {
			v = min(v, gentlePower)
		}
		changes = append(changes, change{f, 0, v})
	}
	w.stopped = false
	w.changedLocked()
	w.mu.Unlock()
	if err := w.applyLocked(changes); err != nil {
		return errors.Join(err, w.emergencyStop())
	}
	return nil
}

// reconnectedLocked carries a stop over a lost USB connection. A wheel that
// lost power has loaded its saved settings and isn't stopped any more. After
// a restart of loom the old values are unknown, so it offers gentle ones.
func (w *wheel) reconnectedLocked() {
	if !isOff(w.settings) {
		w.stopped, w.restore = false, nil
		return
	}
	if !w.stopped {
		w.stopped = true
		w.restore = map[string]int{"power_limit": gentlePower, "total_strength": 100}
	}
	for k, v := range w.restore {
		w.baseline[k][0] = v
	}
}

var errNotStopped = errors.New("this changes the motor's directions; stop the motor first")

// The two directions must match each other, or the wheel's own forces push it
// away from the center and it spins up. They only change while it is stopped.
func isDirection(key string) bool { return key == "encoder_direction" || key == "force_direction" }

func (w *wheel) isStopped() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stopped && w.hw != nil
}

// reverseSteering flips both directions, so they keep matching.
func (w *wheel) reverseSteering() error {
	w.opMu.Lock() // resume needs it too, so the motor stays off meanwhile
	defer w.opMu.Unlock()
	if !w.isStopped() {
		return errNotStopped
	}
	w.mu.Lock()
	var changes []change
	for _, f := range protocol.Fields {
		if isDirection(f.Key) && w.settings != nil {
			changes = append(changes, change{f, 0, -w.settings[f.Key][0]})
		}
	}
	w.mu.Unlock()
	return w.applyLocked(changes)
}

func (w *wheel) setForceDirection(index, value int) error {
	w.opMu.Lock()
	defer w.opMu.Unlock()
	if !w.isStopped() {
		return errNotStopped
	}
	f, _ := protocol.Lookup("force_direction")
	return w.applyLocked([]change{{f, index, value}})
}
