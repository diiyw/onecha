package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type providerProtocol string

const (
	protocolOpenAI          providerProtocol = "openai"
	protocolOpenAIResponses providerProtocol = "openai-responses"
	protocolClaude          providerProtocol = "claude"
	protocolGemini          providerProtocol = "gemini"
)

var providerProtocols = []providerProtocol{protocolOpenAI, protocolOpenAIResponses, protocolClaude, protocolGemini}

func (p providerProtocol) label() string {
	switch p {
	case protocolOpenAIResponses:
		return "OpenAI Responses"
	case protocolClaude:
		return "Claude"
	case protocolGemini:
		return "Gemini"
	default:
		return "Chat Completions"
	}
}

// ProviderConfig describes one chat API endpoint.
type ProviderConfig struct {
	Protocol providerProtocol `json:"protocol"`
	BaseURL  string           `json:"baseUrl"`
	Model    string           `json:"model"`
	Effort   string           `json:"effort"`
}

type providerChannel struct {
	ProviderConfig
	ID         string                       `json:"id"`
	Name       string                       `json:"name"`
	Enabled    bool                         `json:"enabled"`
	Models     []string                     `json:"models"`
	TextOnly   bool                         `json:"textOnly,omitempty"`
	SecretID   string                       `json:"secretId,omitempty"`
	Compaction map[string]compactionOptions `json:"compaction,omitempty"`
}

func (p providerChannel) secretID() string {
	if p.SecretID != "" {
		return p.SecretID
	}
	return p.ID
}

// Plugin is an added MCP endpoint or an installed package of servers and prompts.
type Plugin struct {
	Script   *pluginScript     `json:"script,omitempty"`
	Skills   map[string]string `json:"skills,omitempty"`
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Version  string            `json:"version,omitempty"`
	Enabled  bool              `json:"enabled"`
	MCPURL   string            `json:"mcpUrl,omitempty"`
	Servers  []string          `json:"servers,omitempty"`
	Prompts  []string          `json:"prompts,omitempty"`
	Checksum string            `json:"checksum,omitempty"`
}

// Settings is the persisted application state. API keys are stored separately.
type Settings struct {
	Projects      []Project         `json:"projects,omitempty"`
	ActiveProject string            `json:"activeProject,omitempty"`
	WorkspaceList bool              `json:"workspaceList,omitempty"`
	Channels      []providerChannel `json:"channels"`
	ActiveChannel string            `json:"activeChannel,omitempty"`
	Plugins       []Plugin          `json:"plugins"`
	FileRoots     []string          `json:"fileRoots,omitempty"`
	SkillRoots    []string          `json:"skillRoots,omitempty"`
	Language      uiLanguage        `json:"language,omitempty"`
	ChatFontSize  string            `json:"chatFontSize,omitempty"`
	LightTheme    bool              `json:"lightTheme,omitempty"`
	AllowAllTools bool              `json:"allowAllTools,omitempty"`
}

// store persists settings as JSON on the platform's private filesystem.
type store struct{ path string }

func newStore() *store {
	root, err := os.UserConfigDir()
	if err != nil {
		root = "."
	}
	return &store{path: settingsPath(root)}
}

func settingsPath(root string) string {
	return filepath.Join(appDirectory(root, "oneach", "onecha"), "settings.json")
}

// Keep history, secrets and installed skills together in the existing directory.
// When both names exist, never merge or overwrite either directory.
func appDirectory(root, name, legacyName string) string {
	dir := filepath.Join(root, name)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		legacy := filepath.Join(root, legacyName)
		if info, err := os.Stat(legacy); err == nil && info.IsDir() {
			return legacy
		}
	}
	return dir
}

func defaultProvider(protocol providerProtocol) ProviderConfig {
	switch protocol {
	case protocolOpenAIResponses:
		return ProviderConfig{Protocol: protocol, BaseURL: "https://api.openai.com/v1", Model: "gpt-5-mini", Effort: "medium"}
	case protocolClaude:
		return ProviderConfig{Protocol: protocol, BaseURL: "https://api.anthropic.com/v1", Model: "claude-sonnet-4-6", Effort: "medium"}
	case protocolGemini:
		return ProviderConfig{Protocol: protocol, BaseURL: "https://generativelanguage.googleapis.com/v1beta", Model: "gemini-3.6-flash", Effort: "medium"}
	default:
		return ProviderConfig{Protocol: protocolOpenAI, BaseURL: "https://api.openai.com/v1", Model: "gpt-4o", Effort: "medium"}
	}
}

func (s Settings) activeProvider() providerChannel {
	var first providerChannel
	for _, channel := range s.Channels {
		if !channel.Enabled {
			continue
		}
		if channel.ID == s.ActiveChannel {
			return channel
		}
		if first.ID == "" {
			first = channel
		}
	}
	return first
}

func (s *store) load() Settings {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return Settings{}
	}
	var stored struct {
		Settings
		Provider  *legacyProvider                     `json:"provider"`
		Providers map[providerProtocol]legacyProvider `json:"providers"`
		MCP       []struct {
			Name    string `json:"name"`
			URL     string `json:"url"`
			Enabled bool   `json:"enabled"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return Settings{}
	}
	if stored.Channels == nil && stored.Provider != nil {
		active := stored.Provider.channel()
		stored.ActiveChannel = active.ID
		stored.Channels = append(stored.Channels, active)
		for _, protocol := range providerProtocols {
			if old, ok := stored.Providers[protocol]; ok && protocol != active.Protocol {
				old.Protocol = protocol
				stored.Channels = append(stored.Channels, old.channel())
			}
		}
	}
	for i := range stored.Channels {
		if stored.Channels[i].Effort == "minimal" {
			stored.Channels[i].Effort = "low"
		}
	}
	for _, server := range stored.MCP {
		stored.Plugins = append(stored.Plugins, newMCPPlugin(server.Name, server.URL, server.Enabled))
	}
	if p, ok := stored.project(stored.ActiveProject); !ok || p.Archived {
		stored.ActiveProject = ""
	}
	return stored.Settings
}

type legacyProvider struct {
	ProviderConfig
	CustomModel string `json:"customModel"`
}

func (p legacyProvider) channel() providerChannel {
	defaults := defaultProvider(p.Protocol)
	p.Protocol = defaults.Protocol
	if strings.TrimSpace(p.BaseURL) == "" {
		p.BaseURL = defaults.BaseURL
	}
	models := append([]string(nil), knownModels[p.Protocol]...)
	custom := strings.TrimSpace(p.CustomModel)
	if p.Model == "custom" || p.Model == "" {
		p.Model = custom
	}
	if p.Model == "" {
		p.Model = defaults.Model
	}
	for _, model := range []string{p.Model, custom} {
		if model != "" && !slices.Contains(models, model) {
			models = append(models, model)
		}
	}
	return providerChannel{ProviderConfig: p.ProviderConfig, ID: string(p.Protocol), Name: p.Protocol.label(), Enabled: true, Models: models}
}

func (s *store) save(settings Settings) error {
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return writeSettingsFile(s.path, data, 0o755)
}

func writeSettingsFile(path string, data []byte, dirMode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
