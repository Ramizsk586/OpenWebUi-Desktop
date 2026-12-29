package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

type AppSettings struct {
	LowRamThreads     bool   `json:"low_ram_threads"`
	DisableLocalEmbed bool   `json:"disable_local_embeddings"`
	DisableWebSearch  bool   `json:"disable_web_search"`
	DisableImageGen   bool   `json:"disable_image_gen"`
	DisableCommunity  bool   `json:"disable_community_sharing"`
	DisableArena      bool   `json:"disable_arena_models"`
	AutoStart         bool   `json:"auto_start"`
	MinimizeToTray    bool   `json:"minimize_to_tray"`
	Port              int    `json:"port"`
	ZoomSteps         int    `json:"zoom_steps"`
	CustomEnvPath     string `json:"custom_env_path,omitempty"`
}

var (
	settingsMu sync.Mutex
	Current    = AppSettings{
		LowRamThreads: true,
		Port:          8080,
	}
)

func settingsFilePath() string {
	exe, err := os.Executable()
	if err != nil {
		return filepath.Join("config", "settings.json")
	}
	dir := filepath.Join(filepath.Dir(exe), "config")
	_ = os.MkdirAll(dir, 0755)
	return filepath.Join(dir, "settings.json")
}

func LoadSettings() {
	data, err := os.ReadFile(settingsFilePath())
	if err != nil {
		return
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var s AppSettings
	if err := json.Unmarshal(data, &s); err != nil {
		return
	}
	if s.Port <= 0 || s.Port > 65535 {
		s.Port = 8080
	}
	settingsMu.Lock()
	Current = s
	settingsMu.Unlock()
}

func GetSettings() AppSettings {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return Current
}

func UpdateSettings(fn func(*AppSettings)) {
	settingsMu.Lock()
	fn(&Current)
	s := Current
	settingsMu.Unlock()
	saveSettings(s)
}

func saveSettings(s AppSettings) {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	path := settingsFilePath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}
