package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	MinWindowWidth  = 240
	MinWindowHeight = 160
)

type WindowState struct {
	X         int32 `json:"x"`
	Y         int32 `json:"y"`
	Width     int32 `json:"width"`
	Height    int32 `json:"height"`
	Maximized bool  `json:"maximized"`
}

func windowStateFilePath() string {
	exe, err := os.Executable()
	if err != nil {
		return filepath.Join("config", "window_state.json")
	}
	dir := filepath.Join(filepath.Dir(exe), "config")
	_ = os.MkdirAll(dir, 0755)
	return filepath.Join(dir, "window_state.json")
}

func LoadWindowState() (*WindowState, bool) {
	data, err := os.ReadFile(windowStateFilePath())
	if err != nil {
		return nil, false
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var s WindowState
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, false
	}
	if s.Width < MinWindowWidth || s.Height < MinWindowHeight {
		return nil, false
	}
	return &s, true
}

func SaveWindowState(s WindowState) {
	if s.Width < MinWindowWidth || s.Height < MinWindowHeight {
		return
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	path := windowStateFilePath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}
