package device

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFind(t *testing.T) {
	sys := t.TempDir()
	write := func(path, text string) {
		p := filepath.Join(sys, path)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	write("class/hidraw/hidraw1/device/uevent", "HID_ID=0003:0000046D:0000C408\nHID_PHYS=usb-1/input0\n")
	if _, err := Find(sys); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no wheel: %v", err)
	}
	const wheel = "DRIVER=hid-universal-pidff\nHID_ID=0003:0000045B:000059D7\nHID_PHYS="
	// The joystick interface can get the lower number.
	write("class/hidraw/hidraw4/device/uevent", wheel+"usb-8/input1\n")
	write("class/hidraw/hidraw4/device/report_descriptor", "\x05\x01\x09\x04")
	write("class/hidraw/hidraw5/device/uevent", wheel+"usb-8/input0\n")
	write("class/hidraw/hidraw5/device/report_descriptor", "\x06\x72\xff\x09")
	write("class/input/event6/device/phys", "usb-7/input2\n")
	write("class/input/event6/device/capabilities/ff", "0\n")
	write("class/input/event20/device/phys", "usb-8/input1\n")
	write("class/input/event20/device/capabilities/ff", "11fff0000 0\n")
	p, err := Find(sys)
	if want := (Paths{"/dev/hidraw5", "/dev/hidraw4", "/dev/input/event20"}); err != nil || p != want {
		t.Fatalf("%+v %v", p, err)
	}
}
