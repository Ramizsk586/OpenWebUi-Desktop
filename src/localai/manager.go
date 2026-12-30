package localai

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ServerStatus int

const (
	StatusStopped ServerStatus = iota
	StatusStarting
	StatusRunning
	StatusInstalling
)

func (s ServerStatus) Label() string {
	switch s {
	case StatusStarting:
		return "Starting"
	case StatusRunning:
		return "Running"
	case StatusInstalling:
		return "Installing"
	default:
		return "Stopped"
	}
}

type Snapshot struct {
	Config      Config
	Detected    DetectedBackends
	Models      []ModelFile
	Status      ServerStatus
	LoadedModel *ModelFile
	Logs        []string
	StatusMsg   string
	Scanning    bool
	TotalBytes  int64
}

type Manager struct {
	mu          sync.Mutex
	cfg         Config
	detected    DetectedBackends
	models      []ModelFile
	status      ServerStatus
	loadedModel *ModelFile
	logs        []string
	statusMsg   string
	scanning    bool
	autoPicked  bool
	child       *exec.Cmd
	runGen      uint64
	stopProbe   chan struct{}
	onChange    func()
}

func NewManager(onChange func()) *Manager {
	cfg, hasSaved := LoadConfig()
	if cfg.LlamaServerPath == "" {
		if p, _ := DetectLlamaServerVulkanFirst(); p != "" {
			cfg.LlamaServerPath = p
		}
	}
	return &Manager{
		cfg:        cfg,
		autoPicked: hasSaved,
		onChange:   onChange,
	}
}

func (m *Manager) notify() {
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	modelsCopy := make([]ModelFile, len(m.models))
	copy(modelsCopy, m.models)
	var total int64
	for _, mf := range m.models {
		total += mf.SizeBytes
	}
	logsCopy := make([]string, len(m.logs))
	copy(logsCopy, m.logs)
	var loadedCopy *ModelFile
	if m.loadedModel != nil {
		cp := *m.loadedModel
		loadedCopy = &cp
	}
	return Snapshot{
		Config:      m.cfg,
		Detected:    m.detected,
		Models:      modelsCopy,
		Status:      m.status,
		LoadedModel: loadedCopy,
		Logs:        logsCopy,
		StatusMsg:   m.statusMsg,
		Scanning:    m.scanning,
		TotalBytes:  total,
	}
}

func (m *Manager) UpdateConfig(fn func(*Config)) {
	m.mu.Lock()
	fn(&m.cfg)
	cfg := m.cfg
	m.mu.Unlock()
	cfg.Save()
	m.notify()
}

func (m *Manager) SetBackend(b Backend) {
	m.mu.Lock()
	if m.cfg.Backend == b {
		m.mu.Unlock()
		return
	}
	m.cfg.Backend = b
	m.models = nil
	cfg := m.cfg
	m.mu.Unlock()
	cfg.Save()
	m.notify()
	m.RefreshAll()
}

func (m *Manager) pushLog(line string) {
	m.mu.Lock()
	if len(m.logs) >= 250 {
		m.logs = append([]string(nil), m.logs[50:]...)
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

func (m *Manager) RefreshAll() {
	m.mu.Lock()
	if m.scanning {
		m.mu.Unlock()
		return
	}
	m.scanning = true
	backend := m.cfg.Backend
	modelsDir := strings.TrimSpace(m.cfg.ModelsDir)
	manualLlama := strings.TrimSpace(m.cfg.LlamaServerPath)
	ollamaPort := m.cfg.OllamaPort
	m.mu.Unlock()
	m.notify()

	go func() {
		lmsExe := DetectLmsExe()
		ollamaExe := DetectOllamaExe()
		var llamaExe, llamaVariant string
		if manualLlama != "" && fileExists(manualLlama) {
			llamaExe = manualLlama
			llamaVariant = InferLlamaVariant(manualLlama)
		} else {
			llamaExe, llamaVariant = DetectLlamaServerVulkanFirst()
		}

		detected := DetectedBackends{
			LmsExe:        lmsExe,
			LmsServerOn:   checkLmsServerOn(lmsExe),
			OllamaExe:     ollamaExe,
			OllamaRunning: PortOpen(ollamaPort),
			LlamaExe:      llamaExe,
			LlamaVariant:  llamaVariant,
		}

		var models []ModelFile
		switch backend {
		case BackendLMStudio:
			models = ListLmsModels(lmsExe)
			if len(models) == 0 && dirExists(modelsDir) {
				ScanGGUFRecursive(modelsDir, modelsDir, 0, &models)
			}
		case BackendOllama:
			models = ListOllamaModels(ollamaExe)
		case BackendLlamaCpp:
			if dirExists(modelsDir) {
				ScanGGUFRecursive(modelsDir, modelsDir, 0, &models)
				sort.Slice(models, func(i, j int) bool {
					return strings.ToLower(models[i].DisplayName) < strings.ToLower(models[j].DisplayName)
				})
			}
		}

		needRescan := false
		m.mu.Lock()
		m.scanning = false
		autoSwitch := !m.autoPicked
		m.autoPicked = true
		if autoSwitch {
			preferred := BackendLlamaCpp
			if detected.LmsExe != "" {
				preferred = BackendLMStudio
			} else if detected.OllamaExe != "" {
				preferred = BackendOllama
			}
			if preferred != m.cfg.Backend {
				m.cfg.Backend = preferred
				cfg := m.cfg
				m.detected = detected
				m.models = nil
				m.mu.Unlock()
				cfg.Save()
				needRescan = true
			} else {
				m.detected = detected
				m.models = models
				if m.cfg.LlamaServerPath == "" && detected.LlamaExe != "" {
					m.cfg.LlamaServerPath = detected.LlamaExe
				}
				if m.cfg.Backend == BackendLMStudio && detected.LmsServerOn && m.status == StatusStopped {
					m.status = StatusRunning
				}
				m.mu.Unlock()
			}
		} else {
			m.detected = detected
			m.models = models
			if m.cfg.LlamaServerPath == "" && detected.LlamaExe != "" {
				m.cfg.LlamaServerPath = detected.LlamaExe
			}
			if m.cfg.Backend == BackendLMStudio && detected.LmsServerOn && m.status == StatusStopped {
				m.status = StatusRunning
			}
			m.mu.Unlock()
		}
		m.notify()
		if needRescan {
			m.RefreshAll()
		}
	}()
}

func (m *Manager) LoadModel(model ModelFile) (string, error) {
	m.mu.Lock()
	cfg := m.cfg
	m.mu.Unlock()
	cfg.Save()

	switch cfg.Backend {
	case BackendLMStudio:
		return m.loadViaLMStudio(model, cfg)
	case BackendOllama:
		return m.loadViaOllama(model, cfg)
	default:
		return m.startLlamaCpp(model, cfg)
	}
}

func streamLines(r io.Reader, fn func(string)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 32*1024), 512*1024)
	for sc.Scan() {
		t := strings.TrimSpace(sc.Text())
		if t != "" {
			fn(t)
		}
	}
}

func (m *Manager) loadViaLMStudio(model ModelFile, cfg Config) (string, error) {
	m.mu.Lock()
	lms := m.detected.LmsExe
	m.mu.Unlock()
	if lms == "" {
		lms = DetectLmsExe()
	}
	if lms == "" {
		return "", fmt.Errorf("LM Studio CLI (lms.exe) not found. Install LM Studio or switch to llama.cpp.")
	}

	maxCtx := model.MaxCtx
	if maxCtx < 4096 {
		maxCtx = 4096
	}
	ctxLen := cfg.CtxSize
	if ctxLen > maxCtx {
		ctxLen = maxCtx
	}
	gpuFlag := fmt.Sprintf("%.2f", cfg.LmsGPURatio)
	if cfg.LmsGPURatio <= 0.01 {
		gpuFlag = "off"
	} else if cfg.LmsGPURatio >= 0.99 {
		gpuFlag = "max"
	}

	m.mu.Lock()
	m.runGen++
	gen := m.runGen
	m.status = StatusStarting
	cp := model
	m.loadedModel = &cp
	m.statusMsg = fmt.Sprintf("Loading %s via LM Studio...", model.DisplayName)
	m.mu.Unlock()
	m.pushLog(fmt.Sprintf("[INFO] [LM Studio] Starting server on port %d & loading '%s' (ctx=%d, gpu=%s)...", cfg.Port, model.ModelKey, ctxLen, gpuFlag))

	go func() {
		startArgs := []string{"server", "start", "-p", strconv.Itoa(cfg.Port)}
		if cfg.ServeLAN {
			startArgs = append(startArgs, "--bind", "0.0.0.0")
		}
		if cfg.EnableCORS {
			startArgs = append(startArgs, "--cors")
		}
		if out, err := silentCmd(lms, startArgs...).CombinedOutput(); err == nil || len(out) > 0 {
			for _, l := range strings.Split(string(out), "\n") {
				if t := strings.TrimSpace(l); t != "" {
					m.pushLog("[lms] " + t)
				}
			}
		}

		loadCmd := silentCmd(lms, "load", model.ModelKey, "-c", strconv.Itoa(ctxLen), "--gpu", gpuFlag, "-y")
		stdout, _ := loadCmd.StdoutPipe()
		stderr, _ := loadCmd.StderrPipe()
		if err := loadCmd.Start(); err != nil {
			m.finishGen(gen, StatusStopped, "Failed to launch lms: "+err.Error(), "[ERROR] Failed to launch lms: "+err.Error())
			return
		}
		var wg sync.WaitGroup
		if stdout != nil {
			wg.Add(1)
			go func() { defer wg.Done(); streamLines(stdout, m.pushLog) }()
		}
		if stderr != nil {
			wg.Add(1)
			go func() { defer wg.Done(); streamLines(stderr, m.pushLog) }()
		}
		err := loadCmd.Wait()
		wg.Wait()
		if err != nil {
			m.finishGen(gen, StatusStopped, "lms load failed: "+err.Error(), "[ERROR] lms load failed: "+err.Error())
			return
		}
		msg := fmt.Sprintf("LM Studio running %s on http://127.0.0.1:%d", model.ModelKey, cfg.Port)
		m.finishGen(gen, StatusRunning, msg, "[OK] "+msg)
	}()

	return fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", cfg.Port), nil
}

func (m *Manager) loadViaOllama(model ModelFile, cfg Config) (string, error) {
	m.mu.Lock()
	ollama := m.detected.OllamaExe
	m.mu.Unlock()
	if ollama == "" {
		ollama = DetectOllamaExe()
	}
	if ollama == "" {
		return "", fmt.Errorf("Ollama not found on this device. Install Ollama or switch to LM Studio.")
	}

	if !PortOpen(cfg.OllamaPort) {
		m.pushLog("[INFO] [Ollama] Starting `ollama serve`...")
		c := silentCmd(ollama, "serve")
		if err := c.Start(); err == nil {
			m.mu.Lock()
			m.child = c
			m.mu.Unlock()
		}
	}

	m.mu.Lock()
	cp := model
	m.loadedModel = &cp
	m.status = StatusRunning
	m.statusMsg = fmt.Sprintf("Ollama ready with %s on http://127.0.0.1:%d", model.ModelKey, cfg.OllamaPort)
	m.mu.Unlock()
	m.pushLog(fmt.Sprintf("[OK] Ollama ready with %s on http://127.0.0.1:%d", model.ModelKey, cfg.OllamaPort))
	return fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", cfg.OllamaPort), nil
}

func (m *Manager) startLlamaCpp(model ModelFile, cfg Config) (string, error) {
	exe := strings.TrimSpace(cfg.LlamaServerPath)
	if !fileExists(exe) {
		m.mu.Lock()
		exe = m.detected.LlamaExe
		m.mu.Unlock()
	}
	if !fileExists(exe) {
		exe, _ = DetectLlamaServerVulkanFirst()
	}
	if !fileExists(exe) {
		return "", fmt.Errorf("llama-server.exe not found. Click 'Install llama.cpp' or 'Set Path...' first.")
	}
	if !fileExists(model.Path) {
		return "", fmt.Errorf("Model file not found: %s", model.Path)
	}

	m.ShutdownOwned()

	host := "127.0.0.1"
	if cfg.ServeLAN {
		host = "0.0.0.0"
	}
	args := []string{
		"-m", model.Path,
		"--host", host,
		"--port", strconv.Itoa(cfg.Port),
		"-c", strconv.Itoa(cfg.CtxSize),
		"-ngl", strconv.Itoa(cfg.GPULayers),
		"-t", strconv.Itoa(cfg.CPUThreads),
		"-b", strconv.Itoa(cfg.BatchSize),
		"-ub", strconv.Itoa(cfg.UBatchSize),
	}
	if cfg.FlashAttn {
		args = append(args, "-fa", "on")
	}
	if cfg.MLock {
		args = append(args, "--mlock")
	}
	if !cfg.MMap {
		args = append(args, "--no-mmap")
	}
	if cfg.KVCacheK != "" && cfg.KVCacheK != "f16" {
		args = append(args, "--cache-type-k", cfg.KVCacheK)
	}
	if cfg.KVCacheV != "" && cfg.KVCacheV != "f16" {
		args = append(args, "--cache-type-v", cfg.KVCacheV)
	}
	if extra := strings.Fields(cfg.ExtraArgs); len(extra) > 0 {
		args = append(args, extra...)
	}

	c := silentCmd(exe, args...)
	stdout, _ := c.StdoutPipe()
	stderr, _ := c.StderrPipe()
	if err := c.Start(); err != nil {
		return "", fmt.Errorf("Failed to start llama-server.exe: %w", err)
	}

	probeDone := make(chan struct{})
	m.mu.Lock()
	if m.stopProbe != nil {
		close(m.stopProbe)
	}
	m.runGen++
	gen := m.runGen
	m.child = c
	m.stopProbe = probeDone
	cp := model
	m.loadedModel = &cp
	m.status = StatusStarting
	m.statusMsg = fmt.Sprintf("Loading %s via llama.cpp...", model.DisplayName)
	m.mu.Unlock()

	m.pushLog(fmt.Sprintf("[INFO] [llama.cpp] Starting %s (%s) on %s:%d", InferLlamaVariant(exe), model.DisplayName, host, cfg.Port))

	onLine := func(line string) {
		low := strings.ToLower(line)
		if strings.Contains(low, "server is listening") || strings.Contains(low, "listening on") || strings.Contains(low, "http server listening") {
			m.mu.Lock()
			if m.runGen == gen && m.status == StatusStarting {
				m.status = StatusRunning
				m.statusMsg = fmt.Sprintf("Running %s on http://127.0.0.1:%d", model.DisplayName, cfg.Port)
			}
			m.mu.Unlock()
		}
		m.pushLog(line)
	}

	go func() {
		ticker := time.NewTicker(800 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-probeDone:
				return
			case <-ticker.C:
				if PortOpen(cfg.Port) {
					m.mu.Lock()
					if m.runGen == gen && m.status == StatusStarting {
						m.status = StatusRunning
						m.statusMsg = fmt.Sprintf("Running %s on http://127.0.0.1:%d", model.DisplayName, cfg.Port)
					}
					m.mu.Unlock()
					m.notify()
					return
				}
			}
		}
	}()

	go func() {
		var wg sync.WaitGroup
		if stdout != nil {
			wg.Add(1)
			go func() { defer wg.Done(); streamLines(stdout, onLine) }()
		}
		if stderr != nil {
			wg.Add(1)
			go func() { defer wg.Done(); streamLines(stderr, onLine) }()
		}
		err := c.Wait()
		wg.Wait()

		m.mu.Lock()
		if m.runGen == gen && m.child == c {
			m.child = nil
			m.loadedModel = nil
			m.status = StatusStopped
			m.statusMsg = "Server stopped. Check logs."
			if m.stopProbe == probeDone {
				close(m.stopProbe)
				m.stopProbe = nil
			}
			m.mu.Unlock()
			if err != nil {
				m.pushLog("[INFO] [llama.cpp] Exited: " + err.Error())
			} else {
				m.pushLog("[INFO] [llama.cpp] Exited.")
			}
			return
		}
		m.mu.Unlock()
	}()

	return fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", cfg.Port), nil
}

func (m *Manager) InstallLlamaCpp() {
	m.mu.Lock()
	if m.status == StatusInstalling {
		m.mu.Unlock()
		return
	}
	m.runGen++
	gen := m.runGen
	m.status = StatusInstalling
	m.statusMsg = "Installing llama.cpp via winget..."
	m.mu.Unlock()
	m.pushLog("[INFO] Running: winget install --id ggml.llamacpp -e")

	go func() {
		c := silentCmd("winget", "install", "--id", "ggml.llamacpp", "-e", "--accept-source-agreements", "--accept-package-agreements")
		stdout, _ := c.StdoutPipe()
		stderr, _ := c.StderrPipe()
		if err := c.Start(); err != nil {
			m.finishGen(gen, StatusStopped, "Could not run winget. Click Set Path... to select llama-server.exe.", "[ERROR] Could not run winget: "+err.Error())
			return
		}
		var wg sync.WaitGroup
		if stdout != nil {
			wg.Add(1)
			go func() { defer wg.Done(); streamLines(stdout, m.pushLog) }()
		}
		if stderr != nil {
			wg.Add(1)
			go func() { defer wg.Done(); streamLines(stderr, m.pushLog) }()
		}
		err := c.Wait()
		wg.Wait()
		if err != nil {
			m.finishGen(gen, StatusStopped, "winget failed. Click Set Path... to select llama-server.exe.", "[ERROR] winget failed: "+err.Error())
			return
		}
		m.finishGen(gen, StatusStopped, "llama.cpp installed successfully.", "[OK] llama.cpp installed successfully.")
		m.RefreshAll()
	}()
}

func (m *Manager) finishGen(gen uint64, status ServerStatus, msg, logLine string) {
	m.mu.Lock()
	if m.runGen == gen {
		m.status = status
		m.statusMsg = msg
		if status == StatusStopped {
			m.loadedModel = nil
		}
	}
	m.mu.Unlock()
	if logLine != "" {
		m.pushLog(logLine)
	}
}

func (m *Manager) StopServer() {
	m.mu.Lock()
	backend := m.cfg.Backend
	lms := m.detected.LmsExe
	ollama := m.detected.OllamaExe
	var key string
	if m.loadedModel != nil {
		key = m.loadedModel.ModelKey
	}
	m.runGen++
	if m.stopProbe != nil {
		close(m.stopProbe)
		m.stopProbe = nil
	}
	ch := m.child
	m.child = nil
	m.loadedModel = nil
	if m.status != StatusInstalling {
		m.status = StatusStopped
		m.statusMsg = ""
	}
	m.mu.Unlock()

	if ch != nil && ch.Process != nil {
		_ = silentCmd("taskkill", "/T", "/F", "/PID", strconv.Itoa(ch.Process.Pid)).Run()
	}

	switch backend {
	case BackendLMStudio:
		m.pushLog("[INFO] [LM Studio] Unloading model and stopping server...")
		go func() {
			if lms == "" {
				lms = DetectLmsExe()
			}
			if lms != "" {
				if key != "" {
					_ = silentCmd(lms, "unload", key).Run()
				} else {
					_ = silentCmd(lms, "unload", "--all").Run()
				}
				_ = silentCmd(lms, "server", "stop").Run()
			}
			_ = silentCmd("taskkill", "/F", "/IM", "LM Studio.exe", "/T").Run()
			_ = silentCmd("taskkill", "/F", "/IM", "lms.exe", "/T").Run()
		}()
	case BackendOllama:
		m.pushLog("[INFO] [Ollama] Unloading model and stopping Ollama...")
		go func() {
			if ollama == "" {
				ollama = DetectOllamaExe()
			}
			if ollama != "" && key != "" {
				_ = silentCmd(ollama, "stop", key).Run()
			}
			_ = silentCmd("taskkill", "/F", "/IM", "ollama.exe", "/T").Run()
			_ = silentCmd("taskkill", "/F", "/IM", "ollama app.exe", "/T").Run()
		}()
	case BackendLlamaCpp:
		m.pushLog("[INFO] [llama.cpp] Stopping server and freeing RAM...")
		go func() {
			_ = silentCmd("taskkill", "/F", "/IM", "llama-server.exe", "/T").Run()
		}()
	}
}

func (m *Manager) ShutdownOwned() {
	m.mu.Lock()
	m.runGen++
	if m.stopProbe != nil {
		close(m.stopProbe)
		m.stopProbe = nil
	}
	ch := m.child
	m.child = nil
	m.mu.Unlock()
	if ch != nil && ch.Process != nil {
		_ = silentCmd("taskkill", "/T", "/F", "/PID", strconv.Itoa(ch.Process.Pid)).Run()
	}
}
