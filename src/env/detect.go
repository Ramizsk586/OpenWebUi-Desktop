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

func readCondaEnvsTxt() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(home, ".conda", "environments.txt"))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		p := strings.TrimSpace(strings.TrimPrefix(line, "\xef\xbb\xbf"))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func findCondaActivateBat(envList []string) string {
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

	for _, envDir := range envList {
		cand := filepath.Join(envDir, "Scripts", "activate.bat")
		if fileExists(cand) {
			return cand
		}
	}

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
	for _, d := range "CDEFGHIJKLMNOPQRSTUVWXYZ" {
		root := fmt.Sprintf(`%c:\`, d)
		if _, err := os.Stat(root); err != nil {
			continue
		}
		for _, sub := range []string{"miniconda3", "Miniconda3", "anaconda3", "Anaconda3", "miniforge3", "mambaforge"} {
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

func findOpenWebUIEnv(activateBat string, envList []string) string {
	for _, envDir := range envList {
		if fileExists(filepath.Join(envDir, "Scripts", "open-webui.exe")) {
			return envDir
		}
	}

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

	for _, d := range "CDEFGHIJKLMNOPQRSTUVWXYZ" {
		root := fmt.Sprintf(`%c:\`, d)
		if _, err := os.Stat(root); err != nil {
			continue
		}
		for _, sub := range []string{`OpenWebUi\env`, `OpenWebUI\env`, `open-webui\env`, `openwebui\env`} {
			envDir := filepath.Join(root, sub)
			if fileExists(filepath.Join(envDir, "Scripts", "open-webui.exe")) {
				return envDir
			}
		}
	}

	if p, err := exec.LookPath("open-webui"); err == nil {
		return filepath.Clean(filepath.Join(filepath.Dir(p), ".."))
	}
	return ""
}

func Detect() Result {
	envList := readCondaEnvsTxt()
	activateBat := findCondaActivateBat(envList)
	envPath := findOpenWebUIEnv(activateBat, envList)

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
