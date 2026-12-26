package ffb

import (
	"fmt"
	"sync"
	"time"
)

// Lease is how long a test runs without hearing from the page.
const Lease = 1500 * time.Millisecond

// Lengths are the longest a test may run.
var Lengths = map[Kind]time.Duration{
	Left: 2 * time.Second, Right: 2 * time.Second,
	Spring: 15 * time.Second, Vibrate: 15 * time.Second, Damping: 15 * time.Second,
}

// Running describes the current test.
type Running struct {
	ID       int  `json:"id"`
	Kind     Kind `json:"kind"`
	Strength int  `json:"strength"` // percent
}

// Tester runs one test at a time and makes sure each one ends: the effect
// has a fixed length, and the test stops when the page stops renewing it.
type Tester struct {
	Max      int    // percent
	OnChange func() // called without locks held; may be nil
	after    func(time.Duration, func()) *time.Timer

	mu     sync.Mutex
	nextID int
	run    *Running
	player Player
	lease  *time.Timer
	end    *time.Timer
}

func NewTester(max int, onChange func()) *Tester {
	return &Tester{Max: max, OnChange: onChange, after: time.AfterFunc}
}

// Start replaces any running test. open opens the force device; it is
// closed when the test ends.
func (t *Tester) Start(kind Kind, percent int, open func() (Player, error)) (Running, error) {
	length, ok := Lengths[kind]
	if !ok {
		return Running{}, fmt.Errorf("unknown test %q", kind)
	}
	if percent < 1 || percent > t.Max {
		return Running{}, fmt.Errorf("test strength must be between 1 and %d%%", t.Max)
	}
	t.Stop()
	p, err := open()
	if err != nil {
		return Running{}, err
	}
	t.mu.Lock()
	if t.run != nil { // another tab started one meanwhile
		t.mu.Unlock()
		p.Close()
		return Running{}, fmt.Errorf("another test is running")
	}
	if err := p.Play(Effect{Kind: kind, Strength: float64(percent) / 100, Length: length}); err != nil {
		t.mu.Unlock()
		p.Close()
		return Running{}, err
	}
	t.nextID++
	id := t.nextID
	run := Running{ID: id, Kind: kind, Strength: percent}
	t.run, t.player = &run, p
	t.lease = t.after(Lease, func() { t.stopID(id) })
	t.end = t.after(length, func() { t.stopID(id) })
	t.mu.Unlock()
	t.changed()
	return run, nil
}

// Renew keeps test id running. It reports false if that test has ended.
func (t *Tester) Renew(id int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.run == nil || t.run.ID != id {
		return false
	}
	t.lease.Reset(Lease)
	return true
}

// Stop ends the current test, if any.
func (t *Tester) Stop() { t.stopID(0) }

func (t *Tester) stopID(id int) {
	t.mu.Lock()
	if t.run == nil || (id != 0 && t.run.ID != id) {
		t.mu.Unlock()
		return
	}
	t.lease.Stop()
	t.end.Stop()
	p := t.player
	t.run, t.player = nil, nil
	p.Close() // under the lock, so a new test can't overlap this one
	t.mu.Unlock()
	t.changed()
}

// Current returns the running test, or nil.
func (t *Tester) Current() *Running {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.run == nil {
		return nil
	}
	r := *t.run
	return &r
}

func (t *Tester) changed() {
	if t.OnChange != nil {
		t.OnChange()
	}
}
