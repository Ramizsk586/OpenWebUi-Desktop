package router

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"openwebui-desktop/src/config"
)

const configFileName = "router.json"

type ProviderID string

const (
	ProviderGoogle  ProviderID = "google"
	ProviderChatGPT ProviderID = "chatgpt"
)

type ProviderMeta struct {
	ID            ProviderID
	Name          string
	BaseURL       string
	NativeBaseURL string
	KeyURL        string
	OAuthSetupURL string
	AuthURL       string
	TokenURL      string
	UserInfoURL   string
	DefaultScopes string
	Prefix        string
}

var Providers = []ProviderMeta{
	{
		ID:            ProviderGoogle,
		Name:          "Google (Gemini API)",
		BaseURL:       "https://generativelanguage.googleapis.com/v1beta/openai",
		NativeBaseURL: "https://generativelanguage.googleapis.com/v1beta",
		KeyURL:        "https://aistudio.google.com/apikey",
		OAuthSetupURL: "https://console.cloud.google.com/apis/credentials",
		AuthURL:       "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:      "https://oauth2.googleapis.com/token",
		UserInfoURL:   "https://www.googleapis.com/oauth2/v2/userinfo",
		DefaultScopes: "openid email profile https://www.googleapis.com/auth/generative-language.retriever",
		Prefix:        "google",
	},
	{
		ID:            ProviderChatGPT,
		Name:          "ChatGPT (OpenAI)",
		BaseURL:       "https://api.openai.com/v1",
		KeyURL:        "https://platform.openai.com/api-keys",
		OAuthSetupURL: "https://developers.openai.com/siwc/token-sharing-open-source/profiles-and-sessions",
		AuthURL:       chatgptAuthURL,
		TokenURL:      chatgptTokenURL,
		UserInfoURL:   chatgptUserInfoURL,
		DefaultScopes: chatgptScopes,
		Prefix:        "chatgpt",
	},
}

func MetaFor(id ProviderID) (ProviderMeta, bool) {
	for _, p := range Providers {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderMeta{}, false
}

type AuthType string

const (
	AuthAPIKey      AuthType = "apikey"
	AuthOAuth       AuthType = "oauth"
	AuthChatGPTSIWC AuthType = "chatgpt_siwc"
	AuthCodexOAuth  AuthType = "codex_oauth"
)

type OAuthAppConfig struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
	AuthURL      string `json:"auth_url,omitempty"`
	TokenURL     string `json:"token_url,omitempty"`
	Scopes       string `json:"scopes,omitempty"`
}

type Account struct {
	ID                  string     `json:"id"`
	Provider            ProviderID `json:"provider"`
	AuthType            AuthType   `json:"auth_type,omitempty"`
	Label               string     `json:"label"`
	APIKey              string     `json:"api_key,omitempty"`
	AccessToken         string     `json:"access_token,omitempty"`
	RefreshToken        string     `json:"refresh_token,omitempty"`
	IDToken             string     `json:"id_token,omitempty"`
	ExpiresAtMs         int64      `json:"expires_at_ms,omitempty"`
	EarliestRefreshAtMs int64      `json:"earliest_refresh_at_ms,omitempty"`
	Email               string     `json:"email,omitempty"`
	ClientID            string     `json:"client_id,omitempty"`
	Scopes              string     `json:"scopes,omitempty"`
	Subject             string     `json:"subject,omitempty"`
	WorkspaceID         string     `json:"workspace_id,omitempty"`
	PlanType            string     `json:"plan_type,omitempty"`
	Enabled             bool       `json:"enabled"`
	CooldownUntilMs     int64      `json:"-"`
	ConsecutiveFails    int        `json:"-"`
	LastError           string     `json:"-"`
	LastOKAt            int64      `json:"-"`
	TotalRequests       int64      `json:"-"`
	QuotaSummary        string     `json:"-"`
	QuotaLimitReached   bool       `json:"-"`
}

func (a Account) EffectiveAuthType() AuthType {
	if a.AuthType == AuthCodexOAuth {
		return AuthCodexOAuth
	}
	if a.AuthType == AuthChatGPTSIWC {
		return AuthChatGPTSIWC
	}
	if a.AuthType == AuthOAuth || (a.RefreshToken != "" && a.APIKey == "") {
		if a.Provider == ProviderChatGPT && a.ClientID != "" {
			return AuthChatGPTSIWC
		}
		return AuthOAuth
	}
	return AuthAPIKey
}

func (a Account) MaskedKey() string {
	at := a.EffectiveAuthType()
	if at == AuthOAuth || at == AuthChatGPTSIWC || at == AuthCodexOAuth {
		if a.Email != "" {
			return a.Email
		}
		if at == AuthCodexOAuth {
			return "Codex"
		}
		if at == AuthChatGPTSIWC {
			return "ChatGPT"
		}
		return "OAuth"
	}
	k := strings.TrimSpace(a.APIKey)
	if len(k) <= 8 {
		return "****"
	}
	return k[:4] + "…" + k[len(k)-4:]
}

func (a Account) StatusText(nowMs int64) string {
	if !a.Enabled {
		return "Disabled"
	}
	at := a.EffectiveAuthType()
	if (at == AuthChatGPTSIWC || at == AuthCodexOAuth) && a.AccessToken == "" && a.RefreshToken == "" {
		return "Re-auth needed"
	}
	if a.CooldownUntilMs > nowMs {
		rem := (a.CooldownUntilMs - nowMs + 999) / 1000
		return fmt.Sprintf("Cooldown %ds", rem)
	}
	if a.ConsecutiveFails > 0 {
		return fmt.Sprintf("Ready (fails:%d)", a.ConsecutiveFails)
	}
	return "Ready"
}

type ModelStatus struct {
	ID         string     `json:"id"`
	FullID     string     `json:"full_id"`
	Provider   ProviderID `json:"provider"`
	Healthy    bool       `json:"healthy"`
	LatencyMs  int64      `json:"latency_ms"`
	LastError  string     `json:"last_error,omitempty"`
	ProbedAtMs int64      `json:"probed_at_ms"`
}

type Config struct {
	Port          int                           `json:"port"`
	StickyMode    bool                          `json:"sticky_mode"`
	ChatGPTHostID string                        `json:"chatgpt_host_id,omitempty"`
	OAuthApps     map[ProviderID]OAuthAppConfig `json:"oauth_apps,omitempty"`
	Accounts      []Account                     `json:"accounts"`
}

func DefaultConfig() Config {
	return Config{
		Port:       20128,
		StickyMode: true,
		OAuthApps:  map[ProviderID]OAuthAppConfig{},
		Accounts:   []Account{},
	}
}

type configStore struct {
	mu  sync.Mutex
	cfg Config
}

func loadConfig() Config {
	cfg := DefaultConfig()
	if !config.Exists(configFileName) {
		return cfg
	}
	var loaded Config
	if !config.ReadJSON(configFileName, &loaded) {
		return cfg
	}
	if loaded.Port <= 0 || loaded.Port > 65535 {
		loaded.Port = 20128
	}
	if loaded.OAuthApps == nil {
		loaded.OAuthApps = map[ProviderID]OAuthAppConfig{}
	}
	for pid, app := range loaded.OAuthApps {
		if dec, ok := config.UnprotectSecret(app.ClientSecret); ok {
			app.ClientSecret = dec
			loaded.OAuthApps[pid] = app
		} else {
			app.ClientSecret = ""
			loaded.OAuthApps[pid] = app
		}
	}
	for i := range loaded.Accounts {
		a := &loaded.Accounts[i]
		if a.ID == "" {
			a.ID = fmt.Sprintf("acct-%d-%d", time.Now().UnixNano(), i)
		}
		if v, ok := config.UnprotectSecret(a.APIKey); ok {
			a.APIKey = v
		} else {
			a.APIKey = ""
		}
		if v, ok := config.UnprotectSecret(a.AccessToken); ok {
			a.AccessToken = v
		} else {
			a.AccessToken = ""
		}
		if v, ok := config.UnprotectSecret(a.RefreshToken); ok {
			a.RefreshToken = v
		} else {
			a.RefreshToken = ""
		}
		if v, ok := config.UnprotectSecret(a.IDToken); ok {
			a.IDToken = v
		} else {
			a.IDToken = ""
		}
		if a.AuthType == "" {
			a.AuthType = a.EffectiveAuthType()
		}
	}
	return loaded
}

func (c Config) save() {
	enc := c
	if len(c.OAuthApps) > 0 {
		enc.OAuthApps = make(map[ProviderID]OAuthAppConfig, len(c.OAuthApps))
		for pid, app := range c.OAuthApps {
			app.ClientSecret = config.ProtectSecret(app.ClientSecret)
			enc.OAuthApps[pid] = app
		}
	}
	if len(c.Accounts) > 0 {
		enc.Accounts = make([]Account, len(c.Accounts))
		copy(enc.Accounts, c.Accounts)
		for i := range enc.Accounts {
			enc.Accounts[i].APIKey = config.ProtectSecret(enc.Accounts[i].APIKey)
			enc.Accounts[i].AccessToken = config.ProtectSecret(enc.Accounts[i].AccessToken)
			enc.Accounts[i].RefreshToken = config.ProtectSecret(enc.Accounts[i].RefreshToken)
			enc.Accounts[i].IDToken = config.ProtectSecret(enc.Accounts[i].IDToken)
		}
	}
	config.WriteJSONAtomic(configFileName, enc)
}
