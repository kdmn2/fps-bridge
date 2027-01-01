package couchdoom

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"fps-bridge/internal/fsutil"
)

// Forget removes the launchers below ownedDir from the menu of the couch-doom whose settings are in
// stateDir, and the descriptions of the files named keys. Everything else there stays as it is;
// settings.ini.bridge-bak holds the settings as they were.
func Forget(stateDir, ownedDir string, keys []string) error {
	return errors.Join(change(filepath.Join(stateDir, "settings.ini"), ".bridge-bak", func(text []byte) ([]byte, error) {
		return []byte(withoutLaunchers(string(text), ownedDir)), nil
	}), change(filepath.Join(stateDir, "descriptions.json"), "", func(data []byte) ([]byte, error) {
		return withoutKeys(data, keys)
	}))
}

// change rewrites a file that exists, when fn changes it, with a copy of the old one if backup names
// its ending.
func change(file, backup string, fn func([]byte) ([]byte, error)) error {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	out, err := fn(data)
	if err != nil || string(out) == string(data) {
		return err
	}
	if backup != "" {
		if err := fsutil.WriteFileAtomic(file+backup, data, 0o644); err != nil {
			return err
		}
	}
	return fsutil.WriteFileAtomic(file, out, 0o644)
}

func withoutKeys(data []byte, keys []string) ([]byte, error) {
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err // never overwrite a file we cannot read back
	}
	n := len(all)
	for k := range all {
		for _, gone := range keys {
			if strings.EqualFold(k, gone) {
				delete(all, k)
			}
		}
	}
	if len(all) == n {
		return data, nil
	}
	out, err := json.MarshalIndent(all, "", "  ")
	return append(out, '\n'), err
}

// withoutLaunchers drops the lines "source|path" with a path below ownedDir from the list "items" of
// the section [added_launchers].
func withoutLaunchers(text, ownedDir string) string {
	owned := filepath.Clean(ownedDir) + string(filepath.Separator)
	isOwned := func(entry string) bool {
		_, p, ok := strings.Cut(entry, "|")
		return ok && strings.HasPrefix(filepath.Clean(strings.TrimSpace(p)), owned)
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	inside := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			inside = t == "[added_launchers]"
		}
		if inside && !strings.HasPrefix(t, ";") {
			if key, first, ok := strings.Cut(l, "="); ok && strings.TrimSpace(key) == "items" {
				if isOwned(first) {
					l = key + "="
				}
			} else if isOwned(t) {
				continue
			}
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
