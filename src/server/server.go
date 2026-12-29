package server

import (
	"bufio"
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
)

func URL() string {
	p := config.GetSettings().Port
	if p <= 0 || p > 65535 {
		p = 8080
	}
	return fmt.Sprintf("http://localhost:%d", p)
}

func HealthURL() string {
	return URL() + "/health"
}

var (
	mu  sync.Mutex
	cmd *exec.Cmd
)

func pipeOutput(r io.Reader, onLog func(string)) {
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	for scanner.Scan() {
		onLog(scanner.Text())
	}
}

func waitForReady(onLog func(string), onReady func()) {
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		time.Sleep(1 * time.Second)
		mu.Lock()
		running := cmd != nil
		mu.Unlock()
		if !running {
			return
		}
		resp, err := client.Get(HealthURL())
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				onLog("[OK] Server is ready! Opening Open WebUI...")
				onReady()
				return
			}
		}
	}
}

func Start(activateBat, envPath string, onLog func(string), onReady func()) {
	url := URL()
	port := config.GetSettings().Port
	if port <= 0 || port > 65535 {
		port = 8080
	}
	onLog("[INFO] Activating Conda environment: " + envPath)
	onLog("[INFO] Starting Open WebUI server (" + url + ")...")

	go func() {
		homeDir, err := os.UserHomeDir()
		if err != nil || homeDir == "" {
			homeDir = `C:\`
		}

		c := exec.Command("cmd.exe")
		c.Dir = homeDir
		env := append(os.Environ(), "CORS_ALLOW_ORIGIN="+url)

		s := config.GetSettings()
		var lowRamFlags []string
		if s.LowRamThreads {
			env = append(env, "OMP_NUM_THREADS=2", "MKL_NUM_THREADS=2", "TOKENIZERS_PARALLELISM=false")
			lowRamFlags = append(lowRamFlags, "thread-limit")
		}
		if s.DisableLocalEmbed {
			env = append(env, "RAG_EMBEDDING_ENGINE=openai")
			lowRamFlags = append(lowRamFlags, "no-local-embed")
		}
		if s.DisableWebSearch {
			env = append(env, "ENABLE_RAG_WEB_SEARCH=false")
			lowRamFlags = append(lowRamFlags, "no-web-search")
		}
		if s.DisableImageGen {
			env = append(env, "ENABLE_IMAGE_GENERATION=false")
			lowRamFlags = append(lowRamFlags, "no-image-gen")
		}
		if s.DisableCommunity {
			env = append(env, "ENABLE_COMMUNITY_SHARING=false")
			lowRamFlags = append(lowRamFlags, "no-community-sharing")
		}
		if s.DisableArena {
			env = append(env, "ENABLE_EVALUATION_ARENA_MODELS=false")
			lowRamFlags = append(lowRamFlags, "no-arena")
		}
		if len(lowRamFlags) > 0 {
			onLog("[INFO] Low-RAM options enabled: " + strings.Join(lowRamFlags, ", "))
		}

		c.Env = env
		c.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: createNoWindow,
			CmdLine:       fmt.Sprintf(`cmd.exe /C "call "%s" "%s" && open-webui serve --port %d"`, activateBat, envPath, port),
		}

		stdout, err := c.StdoutPipe()
		if err != nil {
			onLog("[ERROR] Failed to open stdout pipe: " + err.Error())
			return
		}
		stderr, err := c.StderrPipe()
		if err != nil {
			onLog("[ERROR] Failed to open stderr pipe: " + err.Error())
			return
		}
		if err := c.Start(); err != nil {
			onLog("[ERROR] Failed to start server: " + err.Error())
			return
		}

		mu.Lock()
		cmd = c
		mu.Unlock()

		go waitForReady(onLog, onReady)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			pipeOutput(stdout, onLog)
		}()
		go func() {
			defer wg.Done()
			pipeOutput(stderr, onLog)
		}()

		err = c.Wait()
		wg.Wait()

		mu.Lock()
		cmd = nil
		mu.Unlock()

		if err != nil {
			onLog("[INFO] Open WebUI stopped (" + err.Error() + "). Conda environment deactivated.")
		} else {
			onLog("[INFO] Open WebUI stopped. Conda environment deactivated.")
		}
	}()
}

func InstallEnv(activateBat, targetEnv string, onLog func(string), onDone func(bool)) {
	onLog("[INFO] Creating Conda environment (Python 3.11 via conda-forge): " + targetEnv)
	go func() {
		condaRoot := filepath.Clean(filepath.Join(filepath.Dir(activateBat), ".."))
		condaExe := filepath.Join(condaRoot, "Scripts", "conda.exe")

		c := exec.Command("cmd.exe")
		c.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: createNoWindow,
			CmdLine:       fmt.Sprintf(`cmd.exe /C ""%s" create --prefix "%s" --override-channels -c conda-forge python=3.11 -y && call "%s" "%s" && pip install open-webui"`, condaExe, targetEnv, activateBat, targetEnv),
		}

		stdout, err := c.StdoutPipe()
		if err != nil {
			onLog("[ERROR] Failed to open stdout pipe: " + err.Error())
			onDone(false)
			return
		}
		stderr, err := c.StderrPipe()
		if err != nil {
			onLog("[ERROR] Failed to open stderr pipe: " + err.Error())
			onDone(false)
			return
		}
		if err := c.Start(); err != nil {
			onLog("[ERROR] Failed to start installer: " + err.Error())
			onDone(false)
			return
		}

		mu.Lock()
		cmd = c
		mu.Unlock()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); pipeOutput(stdout, onLog) }()
		go func() { defer wg.Done(); pipeOutput(stderr, onLog) }()

		err = c.Wait()
		wg.Wait()

		mu.Lock()
		cmd = nil
		mu.Unlock()

		if err != nil {
			onLog("[ERROR] Installation failed: " + err.Error())
			onDone(false)
			return
		}
		onLog("[OK] Open WebUI installed successfully in " + targetEnv)
		onDone(true)
	}()
}

func Stop() {
	mu.Lock()
	c := cmd
	cmd = nil
	mu.Unlock()

	if c == nil || c.Process == nil {
		return
	}
	killCmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid))
	killCmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	_ = killCmd.Run()
}
