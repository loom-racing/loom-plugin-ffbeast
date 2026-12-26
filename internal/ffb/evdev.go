// Package ffb plays short test forces through Linux's force feedback
// interface, the one games use.
package ffb

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Player plays one effect at a time.
type Player interface {
	Play(e Effect) error
	Close() error // also stops the effect
}

// Kind is a type of test force.
type Kind string

const (
	Left    Kind = "left"
	Right   Kind = "right"
	Spring  Kind = "spring"
	Vibrate Kind = "vibration"
	Damping Kind = "damping"
)

// Effect is a force with a strength from 0 to 1. The wheel ends it by
// itself after Length.
type Effect struct {
	Kind     Kind
	Strength float64
	Length   time.Duration
}

// From linux/input.h.
const (
	evFF       = 0x15
	ffPeriodic = 0x51
	ffConstant = 0x52
	ffSpring   = 0x53
	ffDamper   = 0x55
	ffSine     = 0x5A
	ffGain     = 0x60

	effectSize = 48 // struct ff_effect on 64-bit
	eviocsff   = 1<<30 | effectSize<<16 | 'E'<<8 | 0x80
	eviocrmff  = 1<<30 | 4<<16 | 'E'<<8 | 0x81
)

// vibrationPeriod is 20 Hz, about what a rough road feels like.
const vibrationPeriod = 50 * time.Millisecond

// encode builds a struct ff_effect with id -1 (new).
func encode(e Effect) ([effectSize]byte, error) {
	var b [effectSize]byte
	if !(e.Strength > 0 && e.Strength <= 1) || e.Length <= 0 || e.Length > 30*time.Second {
		return b, fmt.Errorf("bad effect %+v", e)
	}
	u16 := func(o int, v uint16) { binary.NativeEndian.PutUint16(b[o:], v) }
	u16(2, 0xFFFF)
	u16(4, 0x4000)                           // along the steering axis
	u16(10, uint16(e.Length.Milliseconds())) // replay.length
	level := int16(math.Round(e.Strength * math.MaxInt16))
	switch e.Kind {
	case Left, Right:
		u16(0, ffConstant)
		if e.Kind == Left {
			level = -level
		}
		u16(16, uint16(level))
	case Vibrate:
		u16(0, ffPeriodic)
		u16(16, ffSine)
		u16(18, uint16(vibrationPeriod.Milliseconds()))
		u16(20, uint16(level))
	case Spring, Damping:
		u16(0, ffSpring)
		if e.Kind == Damping {
			u16(0, ffDamper)
		}
		for _, o := range []int{16, 28} { // the wheel uses the first axis
			u16(o, uint16(level)*2) // right and left saturation: the force limit
			u16(o+2, uint16(level)*2)
			u16(o+4, uint16(level)) // right and left coefficient
			u16(o+6, uint16(level))
		}
	default:
		return b, fmt.Errorf("unknown test %q", e.Kind)
	}
	return b, nil
}

type evdev struct {
	f  *os.File
	id int16 // -1: nothing uploaded
}

// Open opens an evdev node for playing effects.
func Open(path string) (Player, error) {
	f, err := os.OpenFile(path, os.O_RDWR|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return &evdev{f: f, id: -1}, nil
}

func (d *evdev) ioctl(req, arg uintptr) error {
	conn, err := d.f.SyscallConn()
	if err != nil {
		return err
	}
	var errno unix.Errno
	if err := conn.Control(func(fd uintptr) { _, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, req, arg) }); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

func (d *evdev) event(code uint16, value int32) error {
	var b [24]byte // struct input_event; the kernel ignores the time
	binary.NativeEndian.PutUint16(b[16:], evFF)
	binary.NativeEndian.PutUint16(b[18:], code)
	binary.NativeEndian.PutUint32(b[20:], uint32(value))
	_, err := d.f.Write(b[:])
	return err
}

func (d *evdev) Play(e Effect) error {
	b, err := encode(e)
	if err != nil {
		return err
	}
	d.stop()
	// Full gain, as games set it, so the wheel's own settings decide.
	if err := d.event(ffGain, 0xFFFF); err != nil {
		return err
	}
	if err := d.ioctl(eviocsff, uintptr(unsafe.Pointer(&b[0]))); err != nil {
		return fmt.Errorf("upload effect: %w", err)
	}
	d.id = int16(binary.NativeEndian.Uint16(b[2:]))
	if err := d.event(uint16(d.id), 1); err != nil {
		d.stop()
		return fmt.Errorf("play effect: %w", err)
	}
	return nil
}

func (d *evdev) stop() {
	if d.id < 0 {
		return
	}
	d.event(uint16(d.id), 0)
	d.ioctl(eviocrmff, uintptr(d.id))
	d.id = -1
}

// Close stops the effect. The kernel also removes it when the file closes,
// for example because the plugin crashed.
func (d *evdev) Close() error {
	d.stop()
	return d.f.Close()
}
