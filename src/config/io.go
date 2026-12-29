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

func readJSON(name string, dst any) bool {
	data, err := os.ReadFile(configPath(name))
	if err != nil {
		return false
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	return json.Unmarshal(data, dst) == nil
}

func writeJSONAtomic(name string, v any) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return
	}
	path := configPath(name)
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0644); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}
