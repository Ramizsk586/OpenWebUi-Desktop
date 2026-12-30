package localai

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const createNoWindow = 0x08000000

type ModelFile struct {
	DisplayName string
	ModelKey    string
	Path        string
	SizeBytes   int64
	MetaLabel   string
	ParamsHint  string
	Quant       string
	Arch        string
	MaxCtx      int
}

type DetectedBackends struct {
	LmsExe        string
	LmsServerOn   bool
	OllamaExe     string
	OllamaRunning bool
	LlamaExe      string
	LlamaVariant  string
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

func dirExists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func PortOpen(port int) bool {
	if port <= 0 || port > 65535 {
		return false
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 60*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func DefaultModelsDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		lm := filepath.Join(home, ".lmstudio", "models")
		if dirExists(lm) {
			return lm
		}
		return filepath.Join(home, ".openwebui_models")
	}
	return "models"
}

func whereExe(name string) string {
	out, err := silentCmd("where", name).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		p := strings.TrimSpace(line)
		if fileExists(p) {
			return p
		}
	}
	return ""
}

func DetectLmsExe() string {
	if p := whereExe("lms.exe"); p != "" {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		p := filepath.Join(home, ".lmstudio", "bin", "lms.exe")
		if fileExists(p) {
			return p
		}
	}
	return ""
}

func DetectOllamaExe() string {
	if p := whereExe("ollama.exe"); p != "" {
		return p
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		p := filepath.Join(local, "Programs", "Ollama", "ollama.exe")
		if fileExists(p) {
			return p
		}
	}
	return ""
}

// DetectLlamaServerVulkanFirst prioritizes LM Studio's Vulkan builds (highest version first), then CUDA, then others.
func DetectLlamaServerVulkanFirst() (string, string) {
	type hit struct {
		name string
		path string
	}
	var vulkan, cuda, other []hit

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		backends := filepath.Join(home, ".lmstudio", "extensions", "backends")
		if entries, err := os.ReadDir(backends); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				exe := filepath.Join(backends, e.Name(), "llama-server.exe")
				if !fileExists(exe) {
					continue
				}
				low := strings.ToLower(e.Name())
				switch {
				case strings.Contains(low, "vulkan"):
					vulkan = append(vulkan, hit{name: low, path: exe})
				case strings.Contains(low, "cuda"):
					cuda = append(cuda, hit{name: low, path: exe})
				default:
					other = append(other, hit{name: low, path: exe})
				}
			}
		}
	}

	sortDesc := func(list []hit) {
		sort.Slice(list, func(i, j int) bool { return list[i].name > list[j].name })
	}
	sortDesc(vulkan)
	sortDesc(cuda)
	sortDesc(other)

	for _, list := range [][]hit{vulkan, cuda, other} {
		if len(list) > 0 {
			p := list[0].path
			return p, InferLlamaVariant(p)
		}
	}
	if p := whereExe("llama-server.exe"); p != "" {
		return p, InferLlamaVariant(p)
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		for _, c := range []string{
			filepath.Join(local, "Editor", "llama.cpp", "llama-server.exe"),
			filepath.Join(local, "OpenWebUi", "llama.cpp", "llama-server.exe"),
			filepath.Join(local, "Microsoft", "WinGet", "Links", "llama-server.exe"),
		} {
			if fileExists(c) {
				return c, InferLlamaVariant(c)
			}
		}
	}
	return "", ""
}

func InferLlamaVariant(pathStr string) string {
	low := strings.ToLower(pathStr)
	kind := "Local"
	switch {
	case strings.Contains(low, "vulkan"):
		kind = "Vulkan"
	case strings.Contains(low, "cuda"):
		kind = "CUDA"
	case strings.Contains(low, "rocm"):
		kind = "ROCm"
	case strings.Contains(low, "avx2"):
		kind = "AVX2 CPU"
	}
	parts := strings.FieldsFunc(pathStr, func(r rune) bool {
		return r == '\\' || r == '/' || r == '-'
	})
	for _, part := range parts {
		if strings.Count(part, ".") == 2 && part != "" {
			allVer := true
			for _, r := range part {
				if (r < '0' || r > '9') && r != '.' {
					allVer = false
					break
				}
			}
			if allVer {
				return kind + " " + part
			}
		}
	}
	return kind
}

func checkLmsServerOn(lmsExe string) bool {
	if lmsExe == "" {
		return false
	}
	out, err := silentCmd(lmsExe, "status").Output()
	if err != nil {
		return false
	}
	txt := strings.ToLower(string(out))
	return strings.Contains(txt, "server:  on") || strings.Contains(txt, "server: on")
}

type lmsModelJSON struct {
	Type             string `json:"type"`
	ModelKey         string `json:"modelKey"`
	DisplayName      string `json:"displayName"`
	ParamsString     string `json:"paramsString"`
	SizeBytes        int64  `json:"sizeBytes"`
	MaxContextLength int    `json:"maxContextLength"`
	Architecture     string `json:"architecture"`
	Quantization     *struct {
		Name string `json:"name"`
	} `json:"quantization"`
}

func ListLmsModels(lmsExe string) []ModelFile {
	if lmsExe == "" {
		return nil
	}
	out, err := silentCmd(lmsExe, "ls", "--json").Output()
	if err != nil {
		return nil
	}
	var raw []lmsModelJSON
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil
	}
	var items []ModelFile
	for _, m := range raw {
		if m.Type == "embedding" || m.ModelKey == "" {
			continue
		}
		display := m.DisplayName
		if display == "" {
			display = m.ModelKey
		}
		params := m.ParamsString
		if params == "" {
			params = "GGUF"
		}
		maxCtx := m.MaxContextLength
		if maxCtx <= 0 {
			maxCtx = 8192
		}
		quant := ""
		if m.Quantization != nil {
			quant = m.Quantization.Name
		}
		meta := fmt.Sprintf("%d ctx", maxCtx)
		if maxCtx >= 1024 {
			meta = fmt.Sprintf("%dK ctx", maxCtx/1024)
		}
		items = append(items, ModelFile{
			DisplayName: display,
			ModelKey:    m.ModelKey,
			Path:        m.ModelKey,
			SizeBytes:   m.SizeBytes,
			MetaLabel:   meta,
			ParamsHint:  params,
			Quant:       quant,
			Arch:        m.Architecture,
			MaxCtx:      maxCtx,
		})
	}
	return items
}

func ListOllamaModels(ollamaExe string) []ModelFile {
	if ollamaExe == "" {
		return nil
	}
	out, err := silentCmd(ollamaExe, "list").Output()
	if err != nil {
		return nil
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) <= 1 {
		return nil
	}
	var items []ModelFile
	for _, line := range lines[1:] {
		cols := strings.Fields(line)
		if len(cols) < 4 {
			continue
		}
		tag := cols[0]
		var sizeBytes int64
		modified := "—"
		if len(cols) >= 5 {
			sizeBytes = parseSizeText(cols[2], cols[3])
			modified = strings.Join(cols[4:], " ")
		}
		items = append(items, ModelFile{
			DisplayName: tag,
			ModelKey:    tag,
			Path:        tag,
			SizeBytes:   sizeBytes,
			MetaLabel:   modified,
			ParamsHint:  extractParamsHint(tag),
			Arch:        "ollama",
			MaxCtx:      8192,
		})
	}
	return items
}

func parseSizeText(num, unit string) int64 {
	val, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	switch strings.ToUpper(unit) {
	case "GB":
		return int64(val * 1_073_741_824)
	case "MB":
		return int64(val * 1_048_576)
	case "KB":
		return int64(val * 1024)
	default:
		return int64(val)
	}
}

func ScanGGUFRecursive(base, dir string, depth int, out *[]ModelFile) {
	if depth > 4 || !dirExists(dir) {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() {
			ScanGGUFRecursive(base, p, depth+1, out)
			continue
		}
		fname := e.Name()
		low := strings.ToLower(fname)
		if !strings.HasSuffix(low, ".gguf") || strings.HasPrefix(low, "mmproj") {
			continue
		}
		var sizeBytes int64
		metaLabel := "—"
		if info, err := e.Info(); err == nil {
			sizeBytes = info.Size()
			metaLabel = formatRelTime(info.ModTime())
		}
		stem := strings.TrimSuffix(strings.TrimSuffix(fname, ".gguf"), ".GGUF")
		display := stem
		if rel, err := filepath.Rel(base, filepath.Dir(p)); err == nil && rel != "." && rel != "" {
			display = filepath.ToSlash(rel)
		}
		*out = append(*out, ModelFile{
			DisplayName: display,
			ModelKey:    display,
			Path:        p,
			SizeBytes:   sizeBytes,
			MetaLabel:   metaLabel,
			ParamsHint:  extractParamsHint(display + " " + fname),
			Quant:       extractQuantHint(stem),
			Arch:        "gguf",
			MaxCtx:      32768,
		})
	}
}

func formatRelTime(t time.Time) string {
	d := time.Since(t)
	if d < 0 {
		return "just now"
	}
	secs := int64(d.Seconds())
	switch {
	case secs < 60:
		return "just now"
	case secs < 3600:
		return fmt.Sprintf("%d min ago", secs/60)
	case secs < 86400:
		return fmt.Sprintf("%dh ago", secs/3600)
	default:
		days := secs / 86400
		if days == 1 {
			return "1d ago"
		}
		return fmt.Sprintf("%dd ago", days)
	}
}

func extractParamsHint(s string) string {
	toks := strings.FieldsFunc(s, func(r rune) bool {
		return r == '-' || r == '_' || r == '/' || r == ' ' || r == ':'
	})
	for _, tok := range toks {
		up := strings.ToUpper(tok)
		if !strings.HasSuffix(up, "B") {
			continue
		}
		num := strings.TrimSuffix(up, "B")
		if num == "" {
			continue
		}
		hasDigit := false
		valid := true
		for _, r := range num {
			if r >= '0' && r <= '9' {
				hasDigit = true
			} else if r != '.' {
				valid = false
				break
			}
		}
		if valid && hasDigit {
			return up
		}
	}
	return "GGUF"
}

func extractQuantHint(stem string) string {
	toks := strings.FieldsFunc(stem, func(r rune) bool {
		return r == '-' || r == '_'
	})
	for _, tok := range toks {
		up := strings.ToUpper(tok)
		if len(up) >= 3 && up[0] == 'Q' && up[1] >= '0' && up[1] <= '9' {
			return up
		}
	}
	return ""
}

func FormatBytes(bytes int64) string {
	switch {
	case bytes >= 1_073_741_824:
		return fmt.Sprintf("%.2f GB", float64(bytes)/1_073_741_824)
	case bytes >= 1_048_576:
		return fmt.Sprintf("%.1f MB", float64(bytes)/1_048_576)
	case bytes >= 1024:
		return fmt.Sprintf("%.0f KB", float64(bytes)/1024)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}
