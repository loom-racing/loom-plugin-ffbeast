package ffb

import (
	"encoding/hex"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestEncode(t *testing.T) {
	for _, c := range []struct {
		e    Effect
		want string // struct ff_effect up to the last byte that matters
	}{
		{Effect{Right, 0.1, 2 * time.Second}, "5200ffff004000000000d00700000000" + "cd0c"},
		{Effect{Left, 0.1, 2 * time.Second}, "5200ffff004000000000d00700000000" + "33f3"},
		{Effect{Vibrate, 0.2, 15 * time.Second}, "5100ffff004000000000983a00000000" + "5a0032009919"},
		{Effect{Spring, 0.3, 15 * time.Second}, "5300ffff004000000000983a00000000" + "cc4ccc4c662666260000" + "0000" + "cc4ccc4c66266626"},
		{Effect{Damping, 0.3, 15 * time.Second}, "5500ffff004000000000983a00000000" + "cc4ccc4c66266626"},
	} {
		b, err := encode(c.e)
		if got := hex.EncodeToString(b[:len(c.want)/2]); err != nil || got != c.want {
			t.Errorf("%s:\n got %s\nwant %s (%v)", c.e.Kind, got, c.want, err)
		}
	}
	for _, e := range []Effect{{Left, 0, time.Second}, {Left, 1.1, time.Second}, {Left, 0.1, 0}, {"boom", 0.1, time.Second}} {
		if _, err := encode(e); err == nil {
			t.Errorf("%+v accepted", e)
		}
	}
}

type fakePlayer struct {
	playing, closed atomic.Bool
	effect          Effect
	err             error
}

func (p *fakePlayer) Play(e Effect) error { p.effect = e; p.playing.Store(p.err == nil); return p.err }
func (p *fakePlayer) Close() error        { p.playing.Store(false); p.closed.Store(true); return nil }

func start(t *testing.T, ts *Tester, k Kind) (*fakePlayer, int) {
	t.Helper()
	p := &fakePlayer{}
	r, err := ts.Start(k, 10, func() (Player, error) { return p, nil })
	if err != nil {
		t.Fatal(err)
	}
	return p, r.ID
}

func TestTesterEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := NewTester(30, nil)

		// The page goes away: the lease runs out.
		p, id := start(t, ts, Spring)
		time.Sleep(time.Second)
		if !ts.Renew(id) {
			t.Fatal("renew refused")
		}
		time.Sleep(Lease - time.Millisecond)
		synctest.Wait()
		if !p.playing.Load() {
			t.Fatal("stopped while renewed")
		}
		time.Sleep(2 * time.Millisecond)
		synctest.Wait()
		if p.playing.Load() || !p.closed.Load() || ts.Current() != nil || ts.Renew(id) {
			t.Fatal("still running after the lease")
		}

		// Renewing forever doesn't outlast the test's length.
		p, id = start(t, ts, Left)
		for range 25 {
			time.Sleep(100 * time.Millisecond)
			ts.Renew(id)
		}
		synctest.Wait()
		if p.playing.Load() || p.effect.Length != 2*time.Second {
			t.Fatal("push ran longer than 2 s")
		}

		// A new test replaces the old one, whose tab can't keep it alive.
		old, oldID := start(t, ts, Spring)
		p, _ = start(t, ts, Damping)
		if old.playing.Load() || !p.playing.Load() {
			t.Fatal("tests overlap")
		}
		for range 20 {
			time.Sleep(100 * time.Millisecond)
			if ts.Renew(oldID) {
				t.Fatal("old id renewed the new test")
			}
		}
		synctest.Wait()
		if p.playing.Load() {
			t.Fatal("another tab kept the test alive")
		}
	})
}

func TestTesterLimits(t *testing.T) {
	ts := NewTester(30, nil)
	open := func() (Player, error) { t.Error("opened the wheel for a refused test"); return nil, errors.New("x") }
	for _, pct := range []int{0, -5, 31, 100} {
		if _, err := ts.Start(Left, pct, open); err == nil {
			t.Errorf("%d%% accepted", pct)
		}
	}
	if _, err := ts.Start("boom", 10, open); err == nil {
		t.Error("unknown test accepted")
	}
	p := &fakePlayer{err: errors.New("no")}
	if _, err := ts.Start(Left, 10, func() (Player, error) { return p, nil }); err == nil || !p.closed.Load() || ts.Current() != nil {
		t.Error("failed effect left the device open")
	}
}
