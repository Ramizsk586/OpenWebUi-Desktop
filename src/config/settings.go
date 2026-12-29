package config

import "sync"

const settingsFileName = "settings.json"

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

func LoadSettings() {
	var s AppSettings
	if !readJSON(settingsFileName, &s) {
		return
	}
	if s.Port <= 0 || s.Port > 65535 {
		s.Port = 8080
	}
	if s.ZoomSteps > 10 {
		s.ZoomSteps = 10
	} else if s.ZoomSteps < -5 {
		s.ZoomSteps = -5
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
	writeJSONAtomic(settingsFileName, s)
}
