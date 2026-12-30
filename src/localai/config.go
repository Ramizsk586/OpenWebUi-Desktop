package localai

import (
	"runtime"

	"openwebui-desktop/src/config"
)

const configFileName = "local_ai.json"

type Backend string

const (
	BackendLMStudio Backend = "lmstudio"
	BackendOllama   Backend = "ollama"
	BackendLlamaCpp Backend = "llamacpp"
)

func (b Backend) Label() string {
	switch b {
	case BackendOllama:
		return "Ollama"
	case BackendLlamaCpp:
		return "llama.cpp"
	default:
		return "LM Studio"
	}
}

func ParseBackend(s string) Backend {
	switch s {
	case string(BackendOllama):
		return BackendOllama
	case string(BackendLlamaCpp):
		return BackendLlamaCpp
	default:
		return BackendLMStudio
	}
}

type Config struct {
	Backend         Backend `json:"backend"`
	LlamaServerPath string  `json:"llama_server_path"`
	ModelsDir       string  `json:"models_dir"`
	Port            int     `json:"port"`
	OllamaPort      int     `json:"ollama_port"`
	ServeLAN        bool    `json:"serve_lan"`
	EnableCORS      bool    `json:"enable_cors"`
	CtxSize         int     `json:"ctx_size"`
	GPULayers       int     `json:"gpu_layers"`
	LmsGPURatio     float64 `json:"lms_gpu_ratio"`
	CPUThreads      int     `json:"cpu_threads"`
	BatchSize       int     `json:"batch_size"`
	UBatchSize      int     `json:"ubatch_size"`
	FlashAttn       bool    `json:"flash_attn"`
	MLock           bool    `json:"mlock"`
	MMap            bool    `json:"mmap"`
	KVCacheK        string  `json:"kv_cache_k"`
	KVCacheV        string  `json:"kv_cache_v"`
	ExtraArgs       string  `json:"extra_args"`
}

func DefaultConfig() Config {
	threads := runtime.NumCPU() / 2
	if threads < 2 {
		threads = 2
	}
	return Config{
		Backend:     BackendLMStudio,
		ModelsDir:   DefaultModelsDir(),
		Port:        1234,
		OllamaPort:  11434,
		CtxSize:     8192,
		GPULayers:   36,
		LmsGPURatio: 1.0,
		CPUThreads:  threads,
		BatchSize:   2048,
		UBatchSize:  512,
		FlashAttn:   true,
		MLock:       false,
		MMap:        true,
		KVCacheK:    "f16",
		KVCacheV:    "f16",
	}
}

func LoadConfig() (Config, bool) {
	cfg := DefaultConfig()
	if !config.Exists(configFileName) {
		return cfg, false
	}
	var loaded Config
	if !config.ReadJSON(configFileName, &loaded) {
		return cfg, false
	}
	loaded.Backend = ParseBackend(string(loaded.Backend))
	if loaded.ModelsDir == "" {
		loaded.ModelsDir = cfg.ModelsDir
	}
	if loaded.Port <= 0 || loaded.Port > 65535 {
		loaded.Port = 1234
	}
	if loaded.OllamaPort <= 0 || loaded.OllamaPort > 65535 {
		loaded.OllamaPort = 11434
	}
	if loaded.CtxSize < 512 {
		loaded.CtxSize = 8192
	}
	if loaded.GPULayers < 0 {
		loaded.GPULayers = 0
	}
	if loaded.LmsGPURatio < 0 {
		loaded.LmsGPURatio = 0
	} else if loaded.LmsGPURatio > 1 {
		loaded.LmsGPURatio = 1
	}
	if loaded.CPUThreads < 1 {
		loaded.CPUThreads = cfg.CPUThreads
	}
	if loaded.BatchSize < 64 {
		loaded.BatchSize = 2048
	}
	if loaded.UBatchSize < 32 {
		loaded.UBatchSize = 512
	}
	if loaded.KVCacheK == "" {
		loaded.KVCacheK = "f16"
	}
	if loaded.KVCacheV == "" {
		loaded.KVCacheV = "f16"
	}
	return loaded, true
}

func (c Config) Save() {
	config.WriteJSONAtomic(configFileName, c)
}
