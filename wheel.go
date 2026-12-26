package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/loom-racing/loom-plugin-ffbeast/internal/device"
	"github.com/loom-racing/loom-plugin-ffbeast/internal/ffb"
	"github.com/loom-racing/loom-plugin-ffbeast/internal/presets"
	"github.com/loom-racing/loom-plugin-ffbeast/internal/protocol"
	"github.com/loom-racing/loom/sdk"
)

// options are the module's [module.options].
type options struct {
	Signals      string `toml:"signals"`        // signal prefix
	MaxTestForce int    `toml:"max_test_force"` // percent
}

// hardware is an open wheel; device.Device in production.
type hardware interface {
	ReadSettings() (protocol.Settings, error)
	Write(report []byte) error
	Listen(state func(protocol.State), buttons func(uint64)) error
	OpenForces() (ffb.Player, error)
	Close() error
}

const (
	retryEvery    = time.Second
	publishEvery  = 10 * time.Millisecond
	readBackTries = 10 // 20 ms apart
)

var errNotConnected = errors.New("the wheel is not connected")

type wheel struct {
	opts    options
	presets presets.Store
	open    func() (hardware, error)
	tester  *ffb.Tester
	log     *slog.Logger

	// opMu serializes everything that writes to the wheel or starts a test.
	opMu sync.Mutex
	// writeMu is held for single writes only, so that emergencyStop never
	// waits for a whole operation. Taken before mu.
	writeMu sync.Mutex

	mu        sync.Mutex
	hw        hardware // nil while disconnected
	problem   string   // why it isn't connected
	version   protocol.Version
	settings  protocol.Settings
	baseline  protocol.Settings // as read when the wheel connected
	confirmed bool              // user accepted an unknown firmware version
	inGame    bool
	rebooting bool
	stopped   bool           // by emergencyStop
	restore   map[string]int // stopKeys before the stop
	live      live
	changes   chan struct{} // closed and replaced when anything but live changes
}

// live is the wheel's fast-changing state.
type live struct {
	Angle   float64 `json:"angle"`  // degrees
	Torque  float64 `json:"torque"` // -1..1
	Buttons []int   `json:"buttons"`

	position float64
	pressed  uint64
}

func newWheel(decode sdk.DecodeFunc) (sdk.Module, error) {
	o := options{Signals: "wheel", MaxTestForce: 30}
	if err := decode(&o); err != nil {
		return nil, err
	}
	if o.MaxTestForce < 1 || o.MaxTestForce > 100 {
		return nil, errors.New("max_test_force must be between 1 and 100")
	}
	if o.Signals == "" {
		return nil, errors.New("signals must not be empty")
	}
	dir, err := presets.DefaultDir()
	if err != nil {
		return nil, err
	}
	return makeWheel(o, presets.Store{Dir: dir}, func() (hardware, error) { return device.Open() }), nil
}

func makeWheel(o options, store presets.Store, open func() (hardware, error)) *wheel {
	w := &wheel{opts: o, presets: store, open: open, log: slog.Default(), changes: make(chan struct{})}
	w.tester = ffb.NewTester(o.MaxTestForce, w.changed)
	return w
}

// changed wakes the pages' event streams.
func (w *wheel) changed() {
	w.mu.Lock()
	w.changedLocked()
	w.mu.Unlock()
}

func (w *wheel) changedLocked() {
	close(w.changes)
	w.changes = make(chan struct{})
}

func (w *wheel) Run(ctx context.Context, h sdk.Host) error {
	w.log = h.Log()
	if err := h.ServePage(sdk.Page{Title: "Wheel", Handler: w.handler()}); err != nil {
		return err
	}
	session, err := h.Subscribe("session.active")
	if err != nil {
		return err
	}
	defer session.Close()
	defer w.tester.Stop()

	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { w.connect(ctx, h) })
	for {
		select {
		case <-ctx.Done():
			return nil
		case batch, ok := <-session.C:
			if !ok {
				return nil
			}
			active := batch[len(batch)-1].Value != 0
			w.mu.Lock()
			w.inGame = active
			w.changedLocked()
			w.mu.Unlock()
			if active {
				w.tester.Stop()
			}
		}
	}
}

// connect keeps one connection to the wheel until ctx ends.
func (w *wheel) connect(ctx context.Context, h sdk.Host) {
	h.Set(w.opts.Signals+".connected", 0)
	for {
		hw, err := w.open()
		if err == nil {
			err = w.session(ctx, h, hw)
		}
		if ctx.Err() != nil {
			return
		}
		w.mu.Lock()
		if msg := err.Error(); w.problem != msg {
			w.problem = msg
			w.changedLocked()
			w.log.Info("wheel not connected", "reason", msg)
		}
		w.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryEvery):
		}
	}
}

// session serves one connection and returns why it ended.
func (w *wheel) session(ctx context.Context, h sdk.Host, hw hardware) error {
	var once sync.Once
	closeHW := func() { once.Do(func() { hw.Close() }) }
	defer closeHW()
	defer context.AfterFunc(ctx, closeHW)() // unblocks Listen

	settings, err := hw.ReadSettings()
	if err != nil {
		return err
	}

	started := false
	var published time.Time
	err = hw.Listen(func(s protocol.State) {
		w.mu.Lock()
		if !started {
			// The first state names the firmware; only now is it usable.
			started = true
			if s.Version != w.version {
				w.confirmed = false
			}
			w.hw, w.problem, w.version, w.rebooting = hw, "", s.Version, false
			w.settings, w.baseline = settings, settings.Clone()
			w.reconnectedLocked()
			w.changedLocked()
			w.log.Info("wheel connected", "firmware", s.Version.String())
		}
		w.live.position, w.live.Torque = s.Position, s.Torque
		w.live.Angle = s.Position * float64(w.settings["motion_range"][0]) / 2
		angle := w.live.Angle
		w.mu.Unlock()
		if now := time.Now(); now.Sub(published) >= publishEvery {
			published = now
			p := w.opts.Signals
			h.Publish(sdk.Signal{Name: p + ".connected", Value: 1}, sdk.Signal{Name: p + ".angle", Value: angle}, sdk.Signal{Name: p + ".torque", Value: s.Torque})
		}
	}, func(b uint64) {
		w.mu.Lock()
		w.live.pressed = b
		w.mu.Unlock()
	})

	w.mu.Lock()
	w.hw, w.settings, w.baseline, w.live = nil, nil, nil, live{}
	w.changedLocked()
	w.mu.Unlock()
	w.tester.Stop()
	h.Publish(sdk.Signal{Name: w.opts.Signals + ".connected", Value: 0}, sdk.Signal{Name: w.opts.Signals + ".torque", Value: 0})
	return err
}

// writable returns the wheel if its settings may be changed. Callers hold
// opMu.
func (w *wheel) writable() (hardware, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.hw == nil {
		return nil, errNotConnected
	}
	if !w.version.Supported() && !w.confirmed {
		return nil, fmt.Errorf("firmware %s hasn't been checked with this plugin; confirm on the page first", w.version)
	}
	return w.hw, nil
}

type change struct {
	field        protocol.Field
	index, value int
}

// apply stops any test, writes the changes and reads them back. The page
// always shows what the wheel reports, also when this returns an error.
func (w *wheel) apply(changes []change) error {
	w.opMu.Lock()
	defer w.opMu.Unlock()
	return w.applyLocked(changes)
}

func (w *wheel) applyLocked(changes []change) error {
	hw, err := w.writable()
	if err != nil {
		return err
	}
	// Encode everything first, so a bad value means nothing is written.
	reports := make([][]byte, len(changes))
	for i, c := range changes {
		if reports[i], err = protocol.EncodeSetting(c.field, c.index, c.value); err != nil {
			return err
		}
	}
	w.tester.Stop()
	for i, r := range reports {
		if err = w.send(hw, r, isStopKey(changes[i].field.Key)); err != nil {
			break
		}
	}

	var rejected *change
	for try := range readBackTries {
		if try > 0 {
			time.Sleep(20 * time.Millisecond)
		}
		got, rerr := hw.ReadSettings()
		if rerr != nil {
			return errors.Join(err, fmt.Errorf("couldn't read the settings back: %w", rerr))
		}
		w.mu.Lock()
		if w.hw == hw {
			w.settings = got
			w.changedLocked()
		}
		w.mu.Unlock()
		rejected = nil
		for i, c := range changes {
			if got[c.field.Key][c.index] != c.value {
				rejected = &changes[i]
				break
			}
		}
		if rejected == nil || err != nil {
			break
		}
	}
	if err == nil && rejected != nil {
		err = fmt.Errorf("the wheel didn't accept %s = %d", rejected.field.Label, rejected.value)
	}
	return err
}

// set changes one setting. motorUnlocked is the page's "Edit motor setup".
func (w *wheel) set(key string, index, value int, motorUnlocked bool) error {
	f, ok := protocol.Lookup(key)
	if !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	switch {
	case key == "encoder_direction":
		return errors.New("use Reverse steering, which changes both directions together")
	case key == "force_direction":
		return w.setForceDirection(index, value)
	case f.Group == protocol.Motor && key != "power_limit" && !motorUnlocked:
		return errors.New("press Edit motor setup first")
	}
	return w.apply([]change{{f, index, value}})
}

// unsaved lists what would turn from into to.
func diff(from, to protocol.Settings) []change {
	var out []change
	for _, f := range protocol.Fields {
		for i, v := range to[f.Key] {
			if i < len(from[f.Key]) && from[f.Key][i] != v {
				out = append(out, change{f, i, v})
			}
		}
	}
	return out
}

// undo returns to the settings from when the wheel connected.
func (w *wheel) undo() error {
	w.opMu.Lock()
	defer w.opMu.Unlock()
	w.mu.Lock()
	changes := diff(w.settings, w.baseline)
	if w.stopped { // keep the motor off
		changes = slices.DeleteFunc(changes, func(c change) bool { return isStopKey(c.field.Key) })
	}
	stopped := w.stopped
	w.mu.Unlock()
	if !stopped && slices.ContainsFunc(changes, func(c change) bool { return isDirection(c.field.Key) }) {
		return errNotStopped
	}
	return w.applyLocked(changes)
}

func (w *wheel) loadPreset(name string) error {
	set, err := w.presets.Load(name)
	if err != nil {
		return err
	}
	w.opMu.Lock()
	defer w.opMu.Unlock()
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return errStopped
	}
	var changes []change
	for _, f := range protocol.Fields {
		if v, ok := set[f.Key]; ok && w.settings != nil && w.settings[f.Key][0] != v {
			changes = append(changes, change{f, 0, v})
		}
	}
	w.mu.Unlock()
	return w.applyLocked(changes)
}

func (w *wheel) savePreset(name string) error {
	w.mu.Lock()
	s, stopped := w.settings.Clone(), w.stopped
	w.mu.Unlock()
	if stopped {
		return errStopped // total strength is 0 now
	}
	if s == nil {
		return errNotConnected
	}
	return w.presets.Save(name, s)
}

// command sends a command that isn't a setting.
func (w *wheel) command(c byte) error {
	w.opMu.Lock()
	defer w.opMu.Unlock()
	hw, err := w.writable()
	if err != nil {
		return err
	}
	w.tester.Stop()
	if err := w.send(hw, protocol.Command(c), c == protocol.CommandSave); err != nil {
		return err
	}
	if c == protocol.CommandSave || c == protocol.CommandReboot {
		w.mu.Lock()
		w.rebooting = true
		w.changedLocked()
		w.mu.Unlock()
	}
	return nil
}

func (w *wheel) startTest(kind ffb.Kind, percent int) (ffb.Running, error) {
	w.opMu.Lock()
	defer w.opMu.Unlock()
	hw, err := w.writable()
	if err != nil {
		return ffb.Running{}, err
	}
	w.mu.Lock()
	inGame, off, stopped := w.inGame, w.settings["force_enabled"][0] == 0, w.stopped
	w.mu.Unlock()
	switch {
	case stopped:
		return ffb.Running{}, errStopped
	case inGame:
		return ffb.Running{}, errors.New("a game is running; close it before testing forces")
	case off:
		return ffb.Running{}, errors.New("forces are turned off in the motor setup")
	}
	run, err := w.tester.Start(kind, percent, hw.OpenForces)
	if err != nil {
		return run, err
	}
	// The game, an emergency stop or an unplug may have come in while the test was starting.
	w.mu.Lock()
	stop := w.inGame || w.stopped || w.hw != hw
	w.mu.Unlock()
	if stop {
		w.tester.Stop()
		return ffb.Running{}, errors.New("the test was stopped")
	}
	return run, nil
}

func (w *wheel) confirmFirmware() {
	w.mu.Lock()
	w.confirmed = true
	w.changedLocked()
	w.mu.Unlock()
}

// view is everything the page shows except live values.
type view struct {
	Connected bool              `json:"connected"`
	Problem   string            `json:"problem"`
	Rebooting bool              `json:"rebooting"`
	Firmware  string            `json:"firmware"`
	Locked    bool              `json:"locked"` // unknown firmware, not confirmed
	InGame    bool              `json:"inGame"`
	Stopped   bool              `json:"stopped"` // by the emergency stop
	Power     int               `json:"power"`   // power limit before the stop
	Settings  protocol.Settings `json:"settings"`
	Unsaved   []string          `json:"unsaved"` // "key" or "key.index"
	Presets   []string          `json:"presets"`
	Test      *ffb.Running      `json:"test"`
}

func (w *wheel) view() view {
	names, err := w.presets.List()
	if err != nil {
		w.log.Warn("list presets", "err", err)
		names = []string{}
	}
	test := w.tester.Current()
	w.mu.Lock()
	defer w.mu.Unlock()
	v := view{
		Connected: w.hw != nil, Problem: w.problem, Rebooting: w.rebooting, InGame: w.inGame,
		Stopped: w.stopped, Power: w.restore["power_limit"],
		Settings: w.settings.Clone(), Unsaved: []string{}, Presets: names, Test: test,
	}
	if v.Connected {
		v.Firmware = w.version.String()
		v.Locked = !w.version.Supported() && !w.confirmed
	}
	for _, c := range diff(w.baseline, w.settings) {
		k := c.field.Key
		if w.stopped && isStopKey(k) {
			continue
		}
		if c.field.Count > 1 {
			k = fmt.Sprintf("%s.%d", k, c.index)
		}
		v.Unsaved = append(v.Unsaved, k)
	}
	return v
}

func (w *wheel) liveNow() live {
	w.mu.Lock()
	defer w.mu.Unlock()
	l := w.live
	l.Angle = math.Round(l.Angle*10) / 10
	l.Buttons = []int{}
	for i := range 64 {
		if l.pressed>>i&1 == 1 {
			l.Buttons = append(l.Buttons, i)
		}
	}
	return l
}

func (l live) equal(o live) bool {
	return l.Angle == o.Angle && l.Torque == o.Torque && slices.Equal(l.Buttons, o.Buttons)
}

func (w *wheel) waitChan() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.changes
}
