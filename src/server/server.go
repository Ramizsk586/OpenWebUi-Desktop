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

const createNoWindow = 0x08000000

var (
	mu     sync.Mutex
	cmd    *exec.Cmd
	runGen uint64
	stopCh chan struct{}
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

func trimPath(p string) string {
	return strings.TrimRight(strings.TrimSpace(p), `\/`)
}

func isSafeCmdPath(p string) bool {
	if p == "" {
		return false
	}
	return !strings.ContainsAny(p, "\"&|<>^%\r\n")
}

// setEnv replaces an existing environment variable (case-insensitive on Windows) or appends it.
func setEnv(env []string, key, value string) []string {
	prefix := strings.ToUpper(key) + "="
	entry := key + "=" + value
	for i, e := range env {
		if len(e) >= len(prefix) && strings.EqualFold(e[:len(prefix)], prefix) {
			env[i] = entry
			return env
		}
	}
	return append(env, entry)
}

func pipeOutput(r io.Reader, onLog func(string)) {
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	for scanner.Scan() {
		onLog(scanner.Text())
	}
}

func waitForReady(gen uint64, done <-chan struct{}, healthURL string, onLog func(string), onReady func()) {
	client := &http.Client{Timeout: 2 * time.Second}
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case <-ticker.C:
		}

		mu.Lock()
		active := cmd != nil && runGen == gen
		mu.Unlock()
		if !active {
			return
		}

		resp, err := client.Get(healthURL)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				mu.Lock()
				stillActive := cmd != nil && runGen == gen
				mu.Unlock()
				if stillActive {
					onLog("[OK] Server is ready! Opening Open WebUI...")
					onReady()
				}
				return
			}
		}
	}
}

func buildServerEnv(url string, onLog func(string)) []string {
	env := setEnv(os.Environ(), "CORS_ALLOW_ORIGIN", url)
	s := config.GetSettings()
	var lowRamFlags []string

	if s.LowRamThreads {
		env = setEnv(env, "OMP_NUM_THREADS", "2")
		env = setEnv(env, "MKL_NUM_THREADS", "2")
		env = setEnv(env, "TOKENIZERS_PARALLELISM", "false")
		lowRamFlags = append(lowRamFlags, "thread-limit")
	}
	if s.DisableLocalEmbed {
		env = setEnv(env, "RAG_EMBEDDING_ENGINE", "openai")
		lowRamFlags = append(lowRamFlags, "no-local-embed")
	}
	if s.DisableWebSearch {
		env = setEnv(env, "ENABLE_RAG_WEB_SEARCH", "false")
		lowRamFlags = append(lowRamFlags, "no-web-search")
	}
	if s.DisableImageGen {
		env = setEnv(env, "ENABLE_IMAGE_GENERATION", "false")
		lowRamFlags = append(lowRamFlags, "no-image-gen")
	}
	if s.DisableCommunity {
		env = setEnv(env, "ENABLE_COMMUNITY_SHARING", "false")
		lowRamFlags = append(lowRamFlags, "no-community-sharing")
	}
	if s.DisableArena {
		env = setEnv(env, "ENABLE_EVALUATION_ARENA_MODELS", "false")
		lowRamFlags = append(lowRamFlags, "no-arena")
	}
	if len(lowRamFlags) > 0 {
		onLog("[INFO] Low-RAM options enabled: " + strings.Join(lowRamFlags, ", "))
	}
	return env
}

func runManaged(expectedGen uint64, c *exec.Cmd, onLog func(string), onStarted func(gen uint64, done <-chan struct{}), onExit func(err error, superseded bool)) {
	stdout, err := c.StdoutPipe()
	if err != nil {
		onLog("[ERROR] Failed to open stdout pipe: " + err.Error())
		onExit(err, false)
		return
	}
	stderr, err := c.StderrPipe()
	if err != nil {
		onLog("[ERROR] Failed to open stderr pipe: " + err.Error())
		onExit(err, false)
		return
	}

	mu.Lock()
	cancelled := runGen != expectedGen
	mu.Unlock()
	if cancelled {
		onExit(nil, true)
		return
	}

	if err := c.Start(); err != nil {
		onLog("[ERROR] Failed to start process: " + err.Error())
		onExit(err, false)
		return
	}

	done := make(chan struct{})
	mu.Lock()
	if runGen != expectedGen {
		mu.Unlock()
		killProcessTree(c.Process.Pid)
		_ = c.Wait()
		onExit(nil, true)
		return
	}
	if stopCh != nil {
		close(stopCh)
	}
	cmd = c
	stopCh = done
	mu.Unlock()

	if onStarted != nil {
		onStarted(expectedGen, done)
	}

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
	superseded := runGen != expectedGen || cmd != c
	if !superseded {
		cmd = nil
		if stopCh == done {
			close(stopCh)
			stopCh = nil
		}
	}
	mu.Unlock()

	onExit(err, superseded)
}

func reserveGen() uint64 {
	mu.Lock()
	defer mu.Unlock()
	runGen++
	return runGen
}

func killProcessTree(pid int) {
	killCmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	killCmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	_ = killCmd.Run()
}

func Start(activateBat, envPath string, onLog func(string), onReady func()) {
	activateBat = trimPath(activateBat)
	envPath = trimPath(envPath)
	if !isSafeCmdPath(activateBat) || !isSafeCmdPath(envPath) {
		onLog("[ERROR] Refusing to launch with unsafe characters in Conda path.")
		return
	}
	url := URL()
	healthURL := HealthURL()
	port := config.GetSettings().Port
	if port <= 0 || port > 65535 {
		port = 8080
	}
	gen := reserveGen()

	onLog("[INFO] Activating Conda environment: " + envPath)
	onLog("[INFO] Starting Open WebUI server (" + url + ")...")

	go func() {
		homeDir, err := os.UserHomeDir()
		if err != nil || homeDir == "" {
			homeDir = `C:\`
		}

		c := exec.Command("cmd.exe")
		c.Dir = homeDir
		c.Env = buildServerEnv(url, onLog)
		c.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: createNoWindow,
			CmdLine:       fmt.Sprintf(`cmd.exe /C "call "%s" "%s" && open-webui serve --port %d"`, activateBat, envPath, port),
		}

		runManaged(
			gen,
			c,
			onLog,
			func(gen uint64, done <-chan struct{}) {
				go waitForReady(gen, done, healthURL, onLog, onReady)
			},
			func(err error, superseded bool) {
				if superseded {
					return
				}
				if err != nil {
					onLog("[INFO] Open WebUI stopped (" + err.Error() + "). Conda environment deactivated.")
				} else {
					onLog("[INFO] Open WebUI stopped. Conda environment deactivated.")
				}
			},
		)
	}()
}

func InstallEnv(activateBat, targetEnv string, onLog func(string), onDone func(bool)) {
	activateBat = trimPath(activateBat)
	targetEnv = trimPath(targetEnv)
	if !isSafeCmdPath(activateBat) || !isSafeCmdPath(targetEnv) {
		onLog("[ERROR] Refusing to install with unsafe characters in target path.")
		onDone(false)
		return
	}
	gen := reserveGen()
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

		runManaged(
			gen,
			c,
			onLog,
			nil,
			func(err error, superseded bool) {
				if superseded {
					return
				}
				if err != nil {
					onLog("[ERROR] Installation failed: " + err.Error())
					onDone(false)
					return
				}
				onLog("[OK] Open WebUI installed successfully in " + targetEnv)
				onDone(true)
			},
		)
	}()
}

func Stop() {
	mu.Lock()
	c := cmd
	cmd = nil
	if stopCh != nil {
		close(stopCh)
		stopCh = nil
	}
	runGen++
	mu.Unlock()

	if c == nil || c.Process == nil {
		return
	}
	killProcessTree(c.Process.Pid)
}
