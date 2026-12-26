// Package presets stores named sets of Effects settings as TOML files.
// Motor and input settings are left out: they belong to the hardware.
package presets

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/loom-racing/loom-plugin-ffbeast/internal/protocol"
)

// DefaultDir is $XDG_CONFIG_HOME/loom/ffbeast (~/.config/loom/ffbeast).
func DefaultDir() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "loom", "ffbeast"), err
}

// Store is a directory of presets.
type Store struct{ Dir string }

type file struct {
	Name     string         `toml:"name"`
	Settings map[string]int `toml:"settings"`
}

func (s Store) path(name string) string {
	return filepath.Join(s.Dir, url.PathEscape(name)+".toml")
}

func checkName(name string) error {
	switch {
	case name == "" || name != strings.TrimSpace(name):
		return errors.New("give the preset a name")
	case utf8.RuneCountInString(name) > 60:
		return errors.New("preset names can have up to 60 characters")
	case strings.HasPrefix(name, "."):
		return errors.New("preset names can't start with a dot")
	case !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		return errors.New("preset names can't contain control characters")
	}
	return nil
}

// List returns the preset names in alphabetical order.
func (s Store) List() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, e := range entries {
		base, ok := strings.CutSuffix(e.Name(), ".toml")
		if !ok || strings.HasPrefix(base, ".") {
			continue
		}
		if name, err := url.PathUnescape(base); err == nil {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	return names, nil
}

// Save writes the Effects settings of set, replacing a preset of that name.
func (s Store) Save(name string, set protocol.Settings) error {
	if err := checkName(name); err != nil {
		return err
	}
	f := file{Name: name, Settings: map[string]int{}}
	for _, fd := range protocol.Fields {
		if v := set[fd.Key]; fd.Group == protocol.Effects && len(v) == 1 {
			f.Settings[fd.Key] = v[0]
		}
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(f); err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".save-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(buf.Bytes())
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path(name))
}

// Load returns a preset's settings. Files may be edited by hand, so every
// value is checked; one bad value rejects the whole preset.
func (s Store) Load(name string) (map[string]int, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	var f file
	if _, err := toml.DecodeFile(s.path(name), &f); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("there is no preset %q", name)
		}
		return nil, fmt.Errorf("preset %q: %w", name, err)
	}
	for k, v := range f.Settings {
		fd, ok := protocol.Lookup(k)
		if !ok || fd.Group != protocol.Effects {
			return nil, fmt.Errorf("preset %q: %q can't be set by a preset", name, k)
		}
		if err := fd.Check(0, v); err != nil {
			return nil, fmt.Errorf("preset %q: %w", name, err)
		}
	}
	return f.Settings, nil
}

// Delete removes a preset.
func (s Store) Delete(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	err := os.Remove(s.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("there is no preset %q", name)
	}
	return err
}
