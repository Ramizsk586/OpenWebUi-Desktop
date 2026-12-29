package config

const (
	windowStateFileName = "window_state.json"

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

func LoadWindowState() (*WindowState, bool) {
	var s WindowState
	if !readJSON(windowStateFileName, &s) {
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
	writeJSONAtomic(windowStateFileName, s)
}
