package ngrok

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"openwebui-desktop/src/config"
)

const (
	createNoWindow = 0x08000000
	configFileName = "ngrok.json"
)

type Status int

const (
	StatusStopped Status = iota
	StatusStarting
	StatusRunning
	StatusInstalling
)

func (s Status) Label() string {
	switch s {
	case StatusStarting:
		return "Starting"
	case StatusRunning:
		return "Online"
	case StatusInstalling:
		return "Installing"
	default:
		return "Offline"
	}
}

type SavedConfig struct {
	ExePath      string `json:"exe_path,omitempty"`
	TokenSet     bool   `json:"token_set"`
	LastPublicID string `json:"last_public_url,omitempty"`
}

type Snapshot struct {
	ExePath    string
	Version    string
	Installed  bool
	TokenSet   bool
	Status     Status
	PublicURL  string
	TargetPort int
	StatusMsg  string
	Checking   bool
	Logs       []string
}

type Manager struct {
	mu        sync.Mutex
	cfg       SavedConfig
	exePath   string
	version   string
	status    Status
	publicURL string
	statusMsg string
	checking  bool
	logs      []string
	cmd       *exec.Cmd
	runGen    uint64
	stopCh    chan struct{}
	onChange  func()
}

func silentCmd(exe string, args ...string) *exec.Cmd {
	c := exec.Command(exe, args...)
	c.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	return c
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func NewManager(onChange func()) *Manager {
	var cfg SavedConfig
	_ = config.ReadJSON(configFileName, &cfg)
	return &Manager{
		cfg:      cfg,
		onChange: onChange,
	}
}

func (m *Manager) notify() {
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) pushLog(line string) {
	m.mu.Lock()
	if len(m.logs) >= 200 {
		m.logs = append([]string(nil), m.logs[40:]...)
	}
	m.logs = append(m.logs, line)
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) ClearLogs() {
	m.mu.Lock()
	m.logs = nil
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) UpdateNgrok() {
	m.mu.Lock()
	exe := m.exePath
	if exe == "" || m.status == StatusInstalling {
		m.mu.Unlock()
		return
	}
	m.status = StatusInstalling
	m.statusMsg = "Updating ngrok via 'ngrok update'..."
	m.mu.Unlock()
	m.pushLog("[INFO] Running: ngrok update")

	go func() {
		c := silentCmd(exe, "update")
		stdout, _ := c.StdoutPipe()
		stderr, _ := c.StderrPipe()
		if err := c.Start(); err != nil {
			m.mu.Lock()
			m.status = StatusStopped
			m.statusMsg = "Failed to run ngrok update: " + err.Error()
			m.mu.Unlock()
			m.pushLog("[ERROR] Failed to run ngrok update: " + err.Error())
			return
		}
		stream := func(r io.Reader) {
			sc := bufio.NewScanner(r)
			for sc.Scan() {
				if t := strings.TrimSpace(sc.Text()); t != "" {
					m.pushLog(t)
				}
			}
		}
		var wg sync.WaitGroup
		if stdout != nil {
			wg.Add(1)
			go func() { defer wg.Done(); stream(stdout) }()
		}
		if stderr != nil {
			wg.Add(1)
			go func() { defer wg.Done(); stream(stderr) }()
		}
		err := c.Wait()
		wg.Wait()

		m.mu.Lock()
		m.status = StatusStopped
		if err != nil {
			m.statusMsg = "ngrok update failed. Try downloading manually."
			m.mu.Unlock()
			m.pushLog("[ERROR] ngrok update failed: " + err.Error())
			return
		}
		m.statusMsg = "ngrok updated! Re-checking version..."
		m.mu.Unlock()
		m.pushLog("[OK] ngrok updated successfully.")
		m.CheckInstalled()
	}()
}

func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	port := config.GetSettings().Port
	if port <= 0 || port > 65535 {
		port = 8080
	}
	logsCopy := make([]string, len(m.logs))
	copy(logsCopy, m.logs)
	return Snapshot{
		ExePath:    m.exePath,
		Version:    m.version,
		Installed:  m.exePath != "",
		TokenSet:   m.cfg.TokenSet,
		Status:     m.status,
		PublicURL:  m.publicURL,
		TargetPort: port,
		StatusMsg:  m.statusMsg,
		Checking:   m.checking,
		Logs:       logsCopy,
	}
}

func (m *Manager) SetExePath(p string) {
	p = strings.TrimSpace(p)
	if !fileExists(p) {
		m.mu.Lock()
		m.statusMsg = "Selected file does not exist."
		m.mu.Unlock()
		m.notify()
		return
	}
	m.mu.Lock()
	m.cfg.ExePath = p
	cfg := m.cfg
	m.mu.Unlock()
	config.WriteJSONAtomic(configFileName, cfg)
	m.CheckInstalled()
}

func DetectExe(manualPath string) string {
	if fileExists(manualPath) {
		return manualPath
	}
	if p, err := exec.LookPath("ngrok.exe"); err == nil && fileExists(p) {
		return p
	}
	if p, err := exec.LookPath("ngrok"); err == nil && fileExists(p) {
		return p
	}
	local := os.Getenv("LOCALAPPDATA")
	candidates := []string{
		filepath.Join(local, "Microsoft", "WinGet", "Links", "ngrok.exe"),
		filepath.Join(local, "Programs", "ngrok", "ngrok.exe"),
		filepath.Join(local, "ngrok", "ngrok.exe"),
		`C:\ProgramData\chocolatey\bin\ngrok.exe`,
		`C:\ngrok\ngrok.exe`,
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, "scoop", "shims", "ngrok.exe"),
			filepath.Join(home, "ngrok", "ngrok.exe"),
		)
	}
	for _, c := range candidates {
		if fileExists(c) {
			return c
		}
	}
	// Also scan WinGet Packages folder in case shim isn't on PATH yet.
	if local != "" {
		pkgDir := filepath.Join(local, "Microsoft", "WinGet", "Packages")
		if entries, err := os.ReadDir(pkgDir); err == nil {
			for _, e := range entries {
				if e.IsDir() && strings.Contains(strings.ToLower(e.Name()), "ngrok") {
					cand := filepath.Join(pkgDir, e.Name(), "ngrok.exe")
					if fileExists(cand) {
						return cand
					}
				}
			}
		}
	}
	return ""
}

func readVersion(exe string) string {
	out, err := silentCmd(exe, "version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func checkAuthTokenPresent(exe string) bool {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		for _, p := range []string{
			filepath.Join(local, "ngrok", "ngrok.yml"),
		} {
			if data, err := os.ReadFile(p); err == nil {
				if strings.Contains(string(data), "authtoken:") {
					return true
				}
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, p := range []string{
			filepath.Join(home, ".config", "ngrok", "ngrok.yml"),
			filepath.Join(home, ".ngrok2", "ngrok.yml"),
		} {
			if data, err := os.ReadFile(p); err == nil {
				if strings.Contains(string(data), "authtoken:") {
					return true
				}
			}
		}
	}
	// Fallback: ask ngrok directly where config lives.
	if out, err := silentCmd(exe, "config", "check").CombinedOutput(); err == nil {
		if strings.Contains(strings.ToLower(string(out)), "valid") {
			return true
		}
	}
	return false
}

func (m *Manager) CheckInstalled() {
	m.mu.Lock()
	if m.checking {
		m.mu.Unlock()
		return
	}
	m.checking = true
	manual := m.cfg.ExePath
	m.mu.Unlock()
	m.notify()

	go func() {
		exe := DetectExe(manual)
		var ver string
		var tokenSet bool
		if exe != "" {
			ver = readVersion(exe)
			tokenSet = checkAuthTokenPresent(exe)
		}

		m.mu.Lock()
		m.checking = false
		m.exePath = exe
		m.version = ver
		if exe != "" {
			m.cfg.TokenSet = tokenSet
			if m.cfg.ExePath == "" {
				m.cfg.ExePath = exe
			}
			cfg := m.cfg
			m.mu.Unlock()
			config.WriteJSONAtomic(configFileName, cfg)
		} else {
			m.statusMsg = "ngrok is not installed on this device."
			m.mu.Unlock()
		}
		m.notify()
	}()
}

func (m *Manager) SaveAuthToken(token string) {
	token = strings.TrimSpace(token)
	if token == "" {
		m.mu.Lock()
		m.statusMsg = "Paste your ngrok authtoken into the box first."
		m.mu.Unlock()
		m.notify()
		return
	}
	// Strip accidental command prefix if user copied "ngrok config add-authtoken XXX".
	if idx := strings.LastIndex(token, " "); idx >= 0 {
		token = strings.TrimSpace(token[idx+1:])
	}
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		m.mu.Lock()
		m.statusMsg = "Invalid ngrok authtoken format."
		m.mu.Unlock()
		m.notify()
		return
	}
	m.mu.Lock()
	exe := m.exePath
	m.mu.Unlock()
	if exe == "" {
		m.pushLog("[ERROR] ngrok.exe not found.")
		return
	}

	m.pushLog("[INFO] Saving ngrok authtoken...")
	go func() {
		out, err := silentCmd(exe, "config", "add-authtoken", token).CombinedOutput()
		if txt := strings.TrimSpace(string(out)); txt != "" {
			// Redact the token if ngrok echoes it in stdout/stderr.
			m.pushLog(strings.ReplaceAll(txt, token, "***"))
		}
		if err != nil {
			m.mu.Lock()
			m.statusMsg = "Failed to save authtoken: " + err.Error()
			m.mu.Unlock()
			m.pushLog("[ERROR] Failed to save authtoken: " + err.Error())
			return
		}
		m.mu.Lock()
		m.cfg.TokenSet = true
		m.statusMsg = "Authtoken saved! You can now start a public link."
		cfg := m.cfg
		m.mu.Unlock()
		config.WriteJSONAtomic(configFileName, cfg)
		m.pushLog("[OK] ngrok authtoken configured.")
	}()
}

func (m *Manager) InstallViaWinget() {
	m.mu.Lock()
	if m.status == StatusInstalling {
		m.mu.Unlock()
		return
	}
	m.status = StatusInstalling
	m.statusMsg = "Installing ngrok via winget..."
	m.mu.Unlock()
	m.pushLog("[INFO] Running: winget install --id Ngrok.Ngrok -e")

	go func() {
		c := silentCmd("winget", "install", "--id", "Ngrok.Ngrok", "-e", "--accept-source-agreements", "--accept-package-agreements")
		stdout, _ := c.StdoutPipe()
		stderr, _ := c.StderrPipe()
		if err := c.Start(); err != nil {
			m.mu.Lock()
			m.status = StatusStopped
			m.statusMsg = "Could not run winget. Use Download ngrok or Set Path..."
			m.mu.Unlock()
			m.pushLog("[ERROR] Could not run winget: " + err.Error())
			return
		}
		stream := func(r io.Reader) {
			sc := bufio.NewScanner(r)
			for sc.Scan() {
				if t := strings.TrimSpace(sc.Text()); t != "" {
					m.pushLog(t)
				}
			}
		}
		var wg sync.WaitGroup
		if stdout != nil {
			wg.Add(1)
			go func() { defer wg.Done(); stream(stdout) }()
		}
		if stderr != nil {
			wg.Add(1)
			go func() { defer wg.Done(); stream(stderr) }()
		}
		err := c.Wait()
		wg.Wait()

		m.mu.Lock()
		m.status = StatusStopped
		if err != nil {
			m.statusMsg = "winget install failed. Download ngrok manually or click Set Path..."
			m.mu.Unlock()
			m.pushLog("[ERROR] winget failed: " + err.Error())
			return
		}
		m.statusMsg = "ngrok installed! Checking installation..."
		m.mu.Unlock()
		m.pushLog("[OK] ngrok installed successfully.")
		m.CheckInstalled()
	}()
}

type ngrokLogLine struct {
	URL   string `json:"url"`
	Msg   string `json:"msg"`
	Err   string `json:"err"`
	Level string `json:"lvl"`
}

type ngrokTunnelsResp struct {
	Tunnels []struct {
		PublicURL string `json:"public_url"`
		Proto     string `json:"proto"`
	} `json:"tunnels"`
}

func pollTunnelsAPI(gen uint64, done <-chan struct{}, m *Manager) {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	ticker := time.NewTicker(800 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case <-ticker.C:
		}
		m.mu.Lock()
		active := m.runGen == gen && m.status == StatusStarting
		m.mu.Unlock()
		if !active {
			return
		}
		resp, err := client.Get("http://127.0.0.1:4040/api/tunnels")
		if err != nil {
			continue
		}
		var data ngrokTunnelsResp
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data)
		_ = resp.Body.Close()
		if err != nil {
			continue
		}
		var chosen string
		for _, t := range data.Tunnels {
			if strings.HasPrefix(t.PublicURL, "https://") {
				chosen = t.PublicURL
				break
			}
			if chosen == "" && t.PublicURL != "" {
				chosen = t.PublicURL
			}
		}
		if chosen != "" {
			m.setOnline(gen, chosen)
			return
		}
	}
}

func (m *Manager) setOnline(gen uint64, pubURL string) {
	m.mu.Lock()
	if m.runGen != gen || m.status == StatusRunning {
		m.mu.Unlock()
		return
	}
	m.status = StatusRunning
	m.publicURL = pubURL
	m.cfg.LastPublicID = pubURL
	m.statusMsg = "Public link is live!"
	cfg := m.cfg
	m.mu.Unlock()
	config.WriteJSONAtomic(configFileName, cfg)
	m.pushLog("[OK] Public link ready: " + pubURL)
}

func (m *Manager) StartTunnel() {
	m.mu.Lock()
	exe := m.exePath
	if exe == "" {
		m.mu.Unlock()
		return
	}
	if m.status == StatusStarting || m.status == StatusRunning {
		m.mu.Unlock()
		return
	}
	port := config.GetSettings().Port
	if port <= 0 || port > 65535 {
		port = 8080
	}
	m.runGen++
	gen := m.runGen
	done := make(chan struct{})
	m.stopCh = done
	m.publicURL = ""
	m.status = StatusStarting
	m.statusMsg = fmt.Sprintf("Opening public tunnel to localhost:%d...", port)
	m.mu.Unlock()

	m.pushLog(fmt.Sprintf("[INFO] Starting ngrok http %d...", port))

	go func() {
		c := silentCmd(exe, "http", strconv.Itoa(port), "--log=stdout", "--log-format=json")
		stdout, err := c.StdoutPipe()
		if err != nil {
			m.mu.Lock()
			if m.runGen == gen {
				m.status = StatusStopped
				m.statusMsg = "Failed to start ngrok pipe."
			}
			m.mu.Unlock()
			m.pushLog("[ERROR] " + err.Error())
			return
		}
		stderr, _ := c.StderrPipe()
		if err := c.Start(); err != nil {
			m.mu.Lock()
			if m.runGen == gen {
				m.status = StatusStopped
				m.statusMsg = "Failed to start ngrok: " + err.Error()
			}
			m.mu.Unlock()
			m.pushLog("[ERROR] " + err.Error())
			return
		}

		m.mu.Lock()
		if m.runGen != gen {
			m.mu.Unlock()
			_ = silentCmd("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
			_ = c.Wait()
			return
		}
		m.cmd = c
		m.mu.Unlock()

		go pollTunnelsAPI(gen, done, m)

		handleLine := func(line string) {
			var parsed ngrokLogLine
			if json.Unmarshal([]byte(line), &parsed) == nil && (parsed.Msg != "" || parsed.URL != "" || parsed.Err != "") {
				if parsed.URL != "" && strings.HasPrefix(parsed.URL, "https://") {
					m.setOnline(gen, parsed.URL)
				}
				if parsed.Err != "" && parsed.Err != "<nil>" {
					if strings.Contains(parsed.Err, "ERR_NGROK_121") {
						m.mu.Lock()
						m.statusMsg = "Your ngrok version is too old — click 'Update ngrok' above."
						m.mu.Unlock()
						m.pushLog("[ERROR] ERR_NGROK_121: ngrok version is too old. Click 'Update ngrok' to upgrade.")
						return
					}
					m.pushLog("[ERROR] " + strings.ReplaceAll(parsed.Err, "\r\n", " "))
					return
				}
				if parsed.Msg != "" {
					lvl := "[INFO] "
					if strings.EqualFold(parsed.Level, "eror") || strings.EqualFold(parsed.Level, "crit") {
						lvl = "[ERROR] "
					} else if strings.EqualFold(parsed.Level, "warn") {
						lvl = "[WARN] "
					}
					if parsed.URL != "" {
						m.pushLog(lvl + parsed.Msg + " (" + parsed.URL + ")")
					} else {
						m.pushLog(lvl + parsed.Msg)
					}
				}
				return
			}
			m.pushLog(line)
		}

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			sc := bufio.NewScanner(stdout)
			sc.Buffer(make([]byte, 0, 32*1024), 512*1024)
			for sc.Scan() {
				if t := strings.TrimSpace(sc.Text()); t != "" {
					handleLine(t)
				}
			}
		}()
		if stderr != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sc := bufio.NewScanner(stderr)
				skippingHelp := false
				for sc.Scan() {
					t := strings.TrimSpace(sc.Text())
					if t == "" {
						continue
					}
					// Suppress ngrok's verbose CLI usage dump after an error.
					if t == "NAME:" || t == "USAGE:" || t == "OPTIONS:" || t == "FLAGS:" {
						skippingHelp = true
						continue
					}
					if skippingHelp {
						continue
					}
					if strings.Contains(t, "ERR_NGROK_121") {
						m.mu.Lock()
						m.statusMsg = "Your ngrok version is too old — click 'Update ngrok' above."
						m.mu.Unlock()
						m.pushLog("[ERROR] ERR_NGROK_121: ngrok version is too old. Click 'Update ngrok' to upgrade.")
						continue
					}
					m.pushLog("[WARN] " + t)
				}
			}()
		}

		err = c.Wait()
		wg.Wait()

		m.mu.Lock()
		if m.runGen == gen && m.cmd == c {
			m.cmd = nil
			m.publicURL = ""
			m.status = StatusStopped
			if m.stopCh == done {
				close(m.stopCh)
				m.stopCh = nil
			}
			if err != nil {
				m.statusMsg = "Tunnel stopped. Check logs (make sure your authtoken is saved)."
			} else {
				m.statusMsg = "Tunnel stopped."
			}
			m.mu.Unlock()
			m.pushLog("[INFO] ngrok tunnel stopped.")
			return
		}
		m.mu.Unlock()
	}()
}

func (m *Manager) StopTunnel() {
	m.mu.Lock()
	m.runGen++
	if m.stopCh != nil {
		close(m.stopCh)
		m.stopCh = nil
	}
	c := m.cmd
	m.cmd = nil
	m.publicURL = ""
	if m.status != StatusInstalling {
		m.status = StatusStopped
		m.statusMsg = "Tunnel stopped."
	}
	m.mu.Unlock()

	if c != nil && c.Process != nil {
		_ = silentCmd("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
	}
	m.pushLog("[INFO] Stopping ngrok tunnel...")
}
