// Package device finds the FFBeast wheel and talks to it through hidraw.
package device

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/loom-racing/loom-plugin-ffbeast/internal/ffb"
	"github.com/loom-racing/loom-plugin-ffbeast/internal/protocol"
)

// ErrNotFound means no wheel is plugged in.
var ErrNotFound = errors.New("no FFBeast wheel found")

// silence is how long the wheel may send nothing before it counts as gone.
// It normally sends its state about 500 times a second.
const silence = 2 * time.Second

// Paths are the device nodes of one wheel.
type Paths struct {
	Vendor   string // hidraw: settings, commands, state
	Joystick string // hidraw: buttons and axes; may be empty
	Event    string // evdev: force feedback; may be empty
}

// Find looks for a wheel in sysfs (normally "/sys").
func Find(sysfs string) (Paths, error) {
	var p Paths
	var usb string // e.g. usb-0000:00:14.0-8, to keep to one wheel
	id := fmt.Sprintf("HID_ID=0003:%08X:%08X", protocol.VendorID, protocol.ProductID)
	nodes, _ := filepath.Glob(filepath.Join(sysfs, "class/hidraw/hidraw*"))
	for _, n := range nodes {
		uevent, err := os.ReadFile(filepath.Join(n, "device/uevent"))
		if err != nil || !strings.Contains(string(uevent), id) {
			continue
		}
		var phys string
		for line := range strings.Lines(string(uevent)) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "HID_PHYS="); ok {
				phys, _, _ = strings.Cut(v, "/")
			}
		}
		if usb != "" && phys != usb {
			continue
		}
		usb = phys
		desc, _ := os.ReadFile(filepath.Join(n, "device/report_descriptor"))
		dev := "/dev/" + filepath.Base(n)
		if bytes.HasPrefix(desc, []byte{0x06, 0x72, 0xFF}) { // usage page 0xFF72
			p.Vendor = dev
		} else {
			p.Joystick = dev
		}
	}
	if p.Vendor == "" {
		return Paths{}, ErrNotFound
	}
	events, _ := filepath.Glob(filepath.Join(sysfs, "class/input/event*"))
	for _, e := range events {
		read := func(f string) string {
			b, _ := os.ReadFile(filepath.Join(e, "device", f))
			return strings.TrimSpace(string(b))
		}
		phys, _, _ := strings.Cut(read("phys"), "/")
		if ff := read("capabilities/ff"); phys == usb && ff != "" && ff != "0" {
			p.Event = "/dev/input/" + filepath.Base(e)
		}
	}
	return p, nil
}

// Device is an open wheel.
type Device struct {
	paths  Paths
	vendor *os.File
	joy    *os.File // nil without a joystick interface
}

// Open opens the first wheel.
func Open() (*Device, error) {
	p, err := Find("/sys")
	if err != nil {
		return nil, err
	}
	v, err := os.OpenFile(p.Vendor, os.O_RDWR|unix.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("no permission to open %s; install the udev rule from the plugin's README", p.Vendor)
		}
		return nil, err
	}
	d := &Device{paths: p, vendor: v}
	if p.Joystick != "" {
		// Only for showing pressed buttons, so it's fine without.
		d.joy, _ = os.OpenFile(p.Joystick, os.O_RDONLY|unix.O_NONBLOCK, 0)
	}
	return d, nil
}

func (d *Device) Close() error {
	if d.joy != nil {
		d.joy.Close()
	}
	return d.vendor.Close()
}

// ReadSettings asks the wheel for all its settings.
func (d *Device) ReadSettings() (protocol.Settings, error) {
	reports := map[byte][]byte{}
	for _, id := range protocol.SettingsReports {
		buf := make([]byte, protocol.ReportSize)
		buf[0] = id
		if err := getFeature(d.vendor, buf); err != nil {
			return nil, fmt.Errorf("read settings report 0x%02X: %w", id, err)
		}
		reports[id] = buf
	}
	return protocol.Decode(reports)
}

func getFeature(f *os.File, buf []byte) error {
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno unix.Errno
	err = conn.Control(func(fd uintptr) {
		// HIDIOCGFEATURE(len)
		req := uintptr(3<<30 | len(buf)<<16 | 'H'<<8 | 0x07)
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(&buf[0])))
	})
	if err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

// Write sends an output report (see protocol.Command and EncodeSetting).
func (d *Device) Write(report []byte) error {
	d.vendor.SetWriteDeadline(time.Now().Add(time.Second))
	_, err := d.vendor.Write(report)
	return err
}

// Listen passes on the wheel's state and buttons until it is unplugged,
// goes silent or is closed.
func (d *Device) Listen(state func(protocol.State), buttons func(uint64)) error {
	if d.joy != nil {
		go func() {
			buf := make([]byte, 256)
			for {
				n, err := d.joy.Read(buf)
				if err != nil {
					return
				}
				if b, ok := protocol.ParseButtons(buf[:n]); ok {
					buttons(b)
				}
			}
		}()
	}
	buf := make([]byte, 256)
	for {
		d.vendor.SetReadDeadline(time.Now().Add(silence))
		n, err := d.vendor.Read(buf)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return errors.New("the wheel stopped responding")
		}
		if err != nil {
			return err
		}
		if s, ok := protocol.ParseState(buf[:n]); ok {
			state(s)
		}
	}
}

// OpenForces opens the force feedback device games use.
func (d *Device) OpenForces() (ffb.Player, error) {
	if d.paths.Event == "" {
		return nil, errors.New("Linux doesn't offer force feedback for this wheel (is the hid-universal-pidff driver loaded?)")
	}
	return ffb.Open(d.paths.Event)
}
