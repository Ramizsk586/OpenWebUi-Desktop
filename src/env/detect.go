package env

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type Result struct {
	ActivateBat string
	EnvPath     string
	Ready       bool
	Message     string
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ResolveOpenWebUIEnv returns dir (or dir\env) if it contains Scripts\open-webui.exe.
func ResolveOpenWebUIEnv(dir string) string {
	dir = strings.TrimRight(strings.TrimSpace(dir), `\/`)
	if dir == "" {
		return ""
	}
	if fileExists(filepath.Join(dir, "Scripts", "open-webui.exe")) {
		return dir
	}
	nested := filepath.Join(dir, "env")
	if fileExists(filepath.Join(nested, "Scripts", "open-webui.exe")) {
		return nested
	}
	return ""
}

func existingDrives() []string {
	var drives []string
	for _, d := range "CDEFGHIJKLMNOPQRSTUVWXYZ" {
		root := fmt.Sprintf(`%c:\`, d)
		if _, err := os.Stat(root); err == nil {
			drives = append(drives, root)
		}
	}
	return drives
}

func readCondaEnvsTxt() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(home, ".conda", "environments.txt"))
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		p := strings.TrimSpace(strings.TrimPrefix(line, "\xef\xbb\xbf"))
		if p == "" {
			continue
		}
		key := strings.ToLower(filepath.Clean(p))
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, p)
	}
	return out
}

func findCondaActivateBat(envList, drives []string) string {
	// 1. Check active CONDA_EXE / CONDA_PREFIX environment variables
	if condaExe := os.Getenv("CONDA_EXE"); condaExe != "" {
		cand := filepath.Clean(filepath.Join(filepath.Dir(condaExe), "activate.bat"))
		if fileExists(cand) {
			return cand
		}
	}
	if condaPrefix := os.Getenv("CONDA_PREFIX"); condaPrefix != "" {
		cand := filepath.Join(condaPrefix, "Scripts", "activate.bat")
		if fileExists(cand) {
			return cand
		}
	}

	// 2. Check conda binaries on PATH
	for _, name := range []string{"conda.bat", "conda.exe", "conda"} {
		if p, err := exec.LookPath(name); err == nil {
			dir := filepath.Dir(p)
			for _, rel := range []string{
				"activate.bat",
				filepath.Join("..", "Scripts", "activate.bat"),
				filepath.Join("..", "..", "Scripts", "activate.bat"),
			} {
				cand := filepath.Clean(filepath.Join(dir, rel))
				if fileExists(cand) {
					return cand
				}
			}
		}
	}

	// 3. Check ~/.conda/environments.txt roots
	for _, envDir := range envList {
		cand := filepath.Join(envDir, "Scripts", "activate.bat")
		if fileExists(cand) {
			return cand
		}
	}

	// 4. Common install paths and fixed drives
	home, _ := os.UserHomeDir()
	localApp := os.Getenv("LOCALAPPDATA")
	candidates := []string{
		filepath.Join(home, "miniconda3"),
		filepath.Join(home, "anaconda3"),
		filepath.Join(home, "miniforge3"),
		filepath.Join(localApp, "miniconda3"),
		filepath.Join(localApp, "anaconda3"),
		`C:\ProgramData\miniconda3`,
		`C:\ProgramData\anaconda3`,
	}
	for _, root := range drives {
		for _, sub := range []string{"miniconda3", "anaconda3", "miniforge3", "mambaforge"} {
			candidates = append(candidates, filepath.Join(root, sub))
		}
	}
	for _, root := range candidates {
		if root == "" {
			continue
		}
		cand := filepath.Join(root, "Scripts", "activate.bat")
		if fileExists(cand) {
			return cand
		}
	}
	return ""
}

func findOpenWebUIEnv(activateBat, customEnvPath string, envList, drives []string) string {
	// 1. User-selected custom env path from settings.json
	if p := ResolveOpenWebUIEnv(customEnvPath); p != "" {
		return p
	}

	// 2. ~/.conda/environments.txt
	for _, envDir := range envList {
		if fileExists(filepath.Join(envDir, "Scripts", "open-webui.exe")) {
			return envDir
		}
	}

	// 3. Conda's envs/ directory
	if activateBat != "" {
		condaRoot := filepath.Clean(filepath.Join(filepath.Dir(activateBat), ".."))
		if entries, err := os.ReadDir(filepath.Join(condaRoot, "envs")); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					envDir := filepath.Join(condaRoot, "envs", e.Name())
					if fileExists(filepath.Join(envDir, "Scripts", "open-webui.exe")) {
						return envDir
					}
				}
			}
		}
	}

	// 4. Common OpenWebUi env folders across available drives
	for _, root := range drives {
		for _, sub := range []string{`OpenWebUi\env`, `open-webui\env`, `openwebui\env`} {
			envDir := filepath.Join(root, sub)
			if fileExists(filepath.Join(envDir, "Scripts", "open-webui.exe")) {
				return envDir
			}
		}
	}

	// 5. Fallback: open-webui directly on PATH
	if p, err := exec.LookPath("open-webui"); err == nil {
		return filepath.Clean(filepath.Join(filepath.Dir(p), ".."))
	}
	return ""
}

func Detect(customEnvPath string) Result {
	drives := existingDrives()
	envList := readCondaEnvsTxt()
	activateBat := findCondaActivateBat(envList, drives)
	envPath := findOpenWebUIEnv(activateBat, customEnvPath, envList, drives)

	switch {
	case activateBat == "" && envPath == "":
		return Result{Message: "Conda and Open WebUI were not found on this device."}
	case activateBat == "":
		return Result{EnvPath: envPath, Message: "Conda installation was not found on this device."}
	case envPath == "":
		return Result{ActivateBat: activateBat, Message: "Open WebUI Conda environment was not found on this device."}
	default:
		return Result{ActivateBat: activateBat, EnvPath: envPath, Ready: true}
	}
}
