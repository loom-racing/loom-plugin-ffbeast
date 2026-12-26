package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loom-racing/loom-plugin-ffbeast/internal/device"
	"github.com/loom-racing/loom-plugin-ffbeast/internal/ffb"
	"github.com/loom-racing/loom-plugin-ffbeast/internal/presets"
	"github.com/loom-racing/loom-plugin-ffbeast/internal/protocol"
	"github.com/loom-racing/loom/sdk"
	"github.com/loom-racing/loom/sdk/sdktest"
)

// fakeWheel keeps settings in memory and answers like the real one.
type fakeWheel struct {
	mu       sync.Mutex
	settings protocol.Settings
	version  protocol.Version
	writes   [][]byte
	ignore   byte // setting id it silently refuses
	gone     chan struct{}
	goneOnce sync.Once
	forces   int // open force devices
	played   []ffb.Effect
}

var errGone = errors.New("no such device")

func newFake() *fakeWheel {
	s := protocol.Settings{}
	for _, f := range protocol.Fields {
		s[f.Key] = make([]int, f.Count)
		for i := range s[f.Key] {
			s[f.Key][i] = f.Min
			if f.Options != nil {
				s[f.Key][i] = f.Options[0].Value
			}
		}
	}
	s["motion_range"][0], s["power_limit"][0], s["force_enabled"][0] = 900, 50, 1
	return &fakeWheel{settings: s, version: protocol.Version{Type: 1, Major: 26, Minor: 1, Patch: 1}, ignore: 0xFF, gone: make(chan struct{})}
}

func (f *fakeWheel) unplug() { f.goneOnce.Do(func() { close(f.gone) }) }
func (f *fakeWheel) Close() error {
	f.unplug()
	return nil
}
func (f *fakeWheel) isGone() bool {
	select {
	case <-f.gone:
		return true
	default:
		return false
	}
}

func (f *fakeWheel) ReadSettings() (protocol.Settings, error) {
	if f.isGone() {
		return nil, errGone
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings.Clone(), nil
}

func (f *fakeWheel) Write(r []byte) error {
	if f.isGone() {
		return errGone
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, r)
	if r[1] == 0x14 && r[2] != f.ignore {
		for _, fd := range protocol.Fields { // find the field by its encoding
			for _, v := range []int{int(int8(r[4])), int(r[4]), int(binary.LittleEndian.Uint16(r[4:]))} {
				if e, err := protocol.EncodeSetting(fd, int(r[3]), v); err == nil && string(e) == string(r) {
					f.settings[fd.Key][r[3]] = v
				}
			}
		}
	}
	return nil
}

func (f *fakeWheel) Listen(state func(protocol.State), buttons func(uint64)) error {
	buttons(1<<2 | 1)
	for {
		select {
		case <-f.gone:
			return errGone
		case <-time.After(time.Millisecond):
			state(protocol.State{Version: f.version, Position: -0.5, Torque: 0.25})
		}
	}
}

type fakeForces struct{ f *fakeWheel }

func (f *fakeWheel) OpenForces() (ffb.Player, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forces++
	return fakeForces{f}, nil
}
func (p fakeForces) Play(e ffb.Effect) error {
	p.f.mu.Lock()
	defer p.f.mu.Unlock()
	p.f.played = append(p.f.played, e)
	return nil
}
func (p fakeForces) Close() error {
	p.f.mu.Lock()
	defer p.f.mu.Unlock()
	p.f.forces--
	return nil
}
func (f *fakeWheel) counts() (writes, forces int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.writes), f.forces
}

type rig struct {
	t    *testing.T
	host *sdktest.Host
	w    *wheel
	mu   sync.Mutex
	hw   *fakeWheel // what open returns; nil = unplugged
}

func (r *rig) plug(f *fakeWheel) { r.mu.Lock(); r.hw = f; r.mu.Unlock() }

func newRig(t *testing.T, f *fakeWheel) *rig {
	r := &rig{t: t, host: sdktest.NewHost("wheel"), hw: f}
	r.w = makeWheel(options{Signals: "wheel", MaxTestForce: 30}, presets.Store{Dir: t.TempDir()}, func() (hardware, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.hw == nil || r.hw.isGone() {
			return nil, device.ErrNotFound
		}
		return r.hw, nil
	})
	r.host.Start(t, r.w)
	r.host.WaitFor(t, func() bool { return r.host.Page() != nil })
	if f != nil {
		r.host.WaitFor(t, func() bool { return r.w.view().Connected })
	}
	return r
}

// post returns the error message, or "" on success.
func (r *rig) post(path, body string) string {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.host.Page().ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
	var res struct{ Error string }
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		r.t.Fatalf("%s: %d %q", path, rec.Code, rec.Body)
	}
	if (rec.Code == http.StatusOK) != (res.Error == "") {
		r.t.Fatalf("%s: status %d with error %q", path, rec.Code, res.Error)
	}
	return res.Error
}

func (r *rig) ok(path, body string) {
	r.t.Helper()
	if e := r.post(path, body); e != "" {
		r.t.Fatalf("%s %s: %s", path, body, e)
	}
}

func (r *rig) fails(path, body, want string) {
	r.t.Helper()
	if e := r.post(path, body); e == "" || !strings.Contains(e, want) {
		r.t.Fatalf("%s %s: got %q, want %q", path, body, e, want)
	}
}

func TestSettings(t *testing.T) {
	f := newFake()
	r := newRig(t, f)

	r.ok("/set", `{"key":"motion_range","value":540}`)
	r.ok("/set", `{"key":"button_mode","index":4,"value":2}`)
	r.ok("/set", `{"key":"power_limit","value":55}`) // allowed while the motor setup is locked
	v := r.w.view()
	if v.Settings["motion_range"][0] != 540 || strings.Join(v.Unsaved, " ") != "motion_range button_mode.4 power_limit" {
		t.Fatalf("%v %v", v.Settings["motion_range"], v.Unsaved)
	}
	r.host.WaitFor(t, func() bool { a, _ := r.host.Value("wheel.angle"); return a == -135 }) // uses the new range

	n, _ := f.counts()
	r.fails("/set", `{"key":"motion_range","value":2000}`, "between 10 and 1080")
	r.fails("/set", `{"key":"licence","value":1}`, "unknown setting")
	r.fails("/set", `{"key":"pole_pairs","value":7}`, "Edit motor setup")
	r.fails("/set", `{"key":`, "")
	if m, _ := f.counts(); m != n {
		t.Fatal("a refused change was written")
	}
	r.ok("/set", `{"key":"pole_pairs","value":7,"motor":true}`)

	r.ok("/undo", `{}`)
	if v := r.w.view(); len(v.Unsaved) != 0 || v.Settings["motion_range"][0] != 900 || v.Settings["pole_pairs"][0] != 1 {
		t.Fatalf("undo left %v", v.Unsaved)
	}

	// The wheel ignores a value: say so and show what it really uses.
	f.mu.Lock()
	f.ignore = 4 // total strength
	f.mu.Unlock()
	r.fails("/set", `{"key":"total_strength","value":80}`, "didn't accept Total strength = 80")
	if v := r.w.view(); v.Settings["total_strength"][0] != 0 {
		t.Fatal("page shows a value the wheel refused")
	}
}

func TestCommandsAndReconnect(t *testing.T) {
	f := newFake()
	r := newRig(t, f)
	r.ok("/set", `{"key":"motion_range","value":540}`)
	r.ok("/center", `{}`)
	r.ok("/save", `{}`)
	f.mu.Lock()
	last := f.writes[len(f.writes)-2:]
	f.mu.Unlock()
	if last[0][1] != 0x04 || last[1][1] != 0x02 || !r.w.view().Rebooting {
		t.Fatalf("commands %x", [][]byte{last[0][:3], last[1][:3]})
	}
	f.unplug()
	r.host.WaitFor(t, func() bool { return !r.w.view().Connected })
	r.fails("/set", `{"key":"motion_range","value":540}`, "not connected")
	r.fails("/undo", `{}`, "not connected")
	r.fails("/presets/save", `{"name":"x"}`, "not connected")
	r.fails("/test/start", `{"kind":"left","strength":10}`, "not connected")
	if c, _ := r.host.Value("wheel.connected"); c != 0 {
		t.Error("wheel.connected still 1")
	}

	back := newFake()
	back.settings["motion_range"][0] = 540
	r.plug(back)
	r.host.WaitFor(t, func() bool { return r.w.view().Connected })
	if v := r.w.view(); v.Rebooting || len(v.Unsaved) != 0 || v.Settings["motion_range"][0] != 540 {
		t.Fatalf("after reboot: %+v", v)
	}
}

func TestStartsWithoutWheel(t *testing.T) {
	r := newRig(t, nil)
	r.host.WaitFor(t, func() bool { return strings.Contains(r.w.view().Problem, "no FFBeast wheel") })
}

func TestUnknownFirmware(t *testing.T) {
	f := newFake()
	f.version.Minor = 2
	r := newRig(t, f)
	r.fails("/set", `{"key":"motion_range","value":540}`, "RC.26.2.1")
	r.fails("/save", `{}`, "confirm")
	r.fails("/test/start", `{"kind":"left","strength":10}`, "confirm")
	if n, forces := f.counts(); n != 0 || forces != 0 {
		t.Fatal("wrote to a wheel with unknown firmware")
	}
	r.ok("/confirm-firmware", `{}`)
	r.ok("/set", `{"key":"motion_range","value":540}`)
}

func TestForcesStop(t *testing.T) {
	f := newFake()
	r := newRig(t, f)
	running := func() bool { _, n := f.counts(); return n == 1 && r.w.view().Test != nil }
	start := func() {
		t.Helper()
		r.ok("/test/start", `{"kind":"spring","strength":20}`)
		if !running() {
			t.Fatal("test isn't running")
		}
	}
	r.fails("/test/start", `{"kind":"spring","strength":31}`, "between 1 and 30%")

	start()
	r.ok("/test/stop", `{}`)
	if running() {
		t.Fatal("Stop didn't stop it")
	}
	start()
	r.ok("/set", `{"key":"power_limit","value":60}`)
	if running() {
		t.Fatal("still pushing after a settings change")
	}
	start()
	r.host.Inject(sdk.Signal{Name: "session.active", Value: 1})
	r.host.WaitFor(t, func() bool { return !running() })
	r.fails("/test/start", `{"kind":"left","strength":10}`, "game is running")
	r.host.Inject(sdk.Signal{Name: "session.active", Value: 0})
	r.host.WaitFor(t, func() bool { return !r.w.view().InGame })

	start()
	f.unplug()
	r.host.WaitFor(t, func() bool { return !running() })

	off := newFake()
	off.settings["force_enabled"][0] = 0
	r.plug(off)
	r.host.WaitFor(t, func() bool { return r.w.view().Connected })
	r.fails("/test/start", `{"kind":"left","strength":10}`, "turned off")
}

func TestModuleStopEndsForces(t *testing.T) {
	f := newFake()
	h := sdktest.NewHost("wheel")
	w := makeWheel(options{Signals: "wheel", MaxTestForce: 30}, presets.Store{Dir: t.TempDir()}, func() (hardware, error) { return f, nil })
	stop := h.Start(t, w)
	h.WaitFor(t, func() bool { return w.view().Connected })
	if _, err := w.startTest(ffb.Spring, 10); err != nil {
		t.Fatal(err)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if _, n := f.counts(); n != 0 || !f.isGone() {
		t.Fatal("force or wheel left open after the module stopped")
	}
}

func TestPresets(t *testing.T) {
	f := newFake()
	r := newRig(t, f)
	r.ok("/set", `{"key":"motion_range","value":540}`)
	r.ok("/presets/save", `{"name":"Drift"}`)
	r.ok("/set", `{"key":"motion_range","value":1080}`)
	r.ok("/set", `{"key":"power_limit","value":70}`)
	n, _ := f.counts()
	r.ok("/presets/load", `{"name":"Drift"}`)
	v := r.w.view()
	if v.Settings["motion_range"][0] != 540 || v.Settings["power_limit"][0] != 70 || len(v.Presets) != 1 {
		t.Fatalf("%v %v", v.Settings["motion_range"], v.Presets)
	}
	if m, _ := f.counts(); m != n+1 {
		t.Errorf("%d writes for one difference", m-n)
	}
	r.ok("/presets/delete", `{"name":"Drift"}`)
	r.fails("/presets/load", `{"name":"Drift"}`, "no preset")
}

func TestPageAndEvents(t *testing.T) {
	r := newRig(t, newFake())
	rec := httptest.NewRecorder()
	r.host.Page().ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Header().Get(sdk.LayoutHeader) == "" || !strings.Contains(rec.Body.String(), `"key":"motion_range"`) {
		t.Fatalf("page: %v", rec.Header())
	}
	for _, p := range []string{"/static/wheel.js", "/static/wheel.css"} {
		rec := httptest.NewRecorder()
		if r.host.Page().ServeHTTP(rec, httptest.NewRequest("GET", p, nil)); rec.Code != 200 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}

	srv := httptest.NewServer(r.host.Page())
	defer srv.Close()
	res, err := http.Get(srv.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	go r.w.set("motion_range", 0, 720, false)
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(nil, 1<<20)
	var sawButtons, sawChange bool
	for !(sawButtons && sawChange) && sc.Scan() {
		sawButtons = sawButtons || strings.Contains(sc.Text(), `"buttons":[0,2]`)
		sawChange = sawChange || strings.Contains(sc.Text(), `"motion_range":[720]`)
	}
	if !sawButtons || !sawChange {
		t.Fatalf("buttons %v, change %v", sawButtons, sawChange)
	}
}

// The licence report holds the device's key. Nothing may ever ask for it.
func TestNeverReadsLicence(t *testing.T) {
	for _, id := range protocol.SettingsReports {
		if id == 0x25 {
			t.Fatal("reads the licence report")
		}
	}
	src, _ := os.ReadFile("internal/device/device.go")
	if strings.Contains(string(src), "0x25") {
		t.Fatal("device code mentions the licence report")
	}
}
