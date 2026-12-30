package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

var (
	dirOnce sync.Once
	dirPath string
)

func configDir() string {
	dirOnce.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			dirPath = "config"
		} else {
			dirPath = filepath.Join(filepath.Dir(exe), "config")
		}
		_ = os.MkdirAll(dirPath, 0755)
	})
	return dirPath
}

func configPath(name string) string {
	return filepath.Join(configDir(), name)
}

// ReadJSON reads and unmarshals a JSON file from the app config directory (stripping an optional UTF-8 BOM).
func ReadJSON(name string, dst any) bool {
	data, err := os.ReadFile(configPath(name))
	if err != nil {
		return false
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	return json.Unmarshal(data, dst) == nil
}

// WriteJSONAtomic atomically writes v as indented JSON inside the app config directory
// with owner-only permissions (0600) and a unique temp file to prevent concurrent write races.
func WriteJSONAtomic(name string, v any) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return
	}
	path := configPath(name)
	dir := filepath.Dir(path)
	_ = os.MkdirAll(dir, 0700)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	_ = tmp.Chmod(0600)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
	}
}

// Exists reports whether a named config file exists inside the app config directory.
func Exists(name string) bool {
	st, err := os.Stat(configPath(name))
	return err == nil && !st.IsDir()
}

func readJSON(name string, dst any) bool { return ReadJSON(name, dst) }
func writeJSONAtomic(name string, v any) { WriteJSONAtomic(name, v) }
