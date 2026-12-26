package presets

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/loom-racing/loom-plugin-ffbeast/internal/protocol"
)

func TestRoundTrip(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "new", "dir")}
	if names, err := s.List(); err != nil || len(names) != 0 {
		t.Fatalf("empty: %v %v", names, err)
	}
	set := protocol.Settings{"motion_range": {540}, "game_constant_direction": {-1}, "power_limit": {90}, "pin_mode": {1, 1}}
	for _, name := range []string{"drift", "Rally / żwir 50%", "../../escape", "BeamNG"} {
		err := s.Save(name, set)
		if strings.HasPrefix(name, ".") {
			if err == nil {
				t.Errorf("%q accepted", name)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.Load(name)
		// The power limit and pins must never travel with a preset.
		if want := (map[string]int{"motion_range": 540, "game_constant_direction": -1}); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v %v", name, got, err)
		}
	}
	names, _ := s.List()
	if want := []string{"BeamNG", "drift", "Rally / żwir 50%"}; !reflect.DeepEqual(names, want) {
		t.Errorf("List = %q", names)
	}
	if err := s.Delete("drift"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("drift"); err == nil {
		t.Error("deleted preset still loads")
	}
	for _, bad := range []string{"", " x", "a\nb", strings.Repeat("x", 61)} {
		if s.Save(bad, set) == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
}

func TestHandEditedPreset(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for text, want := range map[string]string{
		"[settings]\nmotion_range = 5000":  "between 10 and 1080",
		"[settings]\npower_limit = 100":    "can't be set by a preset",
		"[settings]\nnonsense = 1":         "can't be set by a preset",
		"[settings]\nmotion_range = \"x\"": "preset",
		"not toml":                         "preset",
	} {
		os.WriteFile(filepath.Join(s.Dir, "p.toml"), []byte(text), 0o644)
		if _, err := s.Load("p"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", text, err)
		}
	}
}
