package chat

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLegacyMCPMigratesToPlugins(t *testing.T) {
	store := store{path: filepath.Join(t.TempDir(), "settings.json")}
	legacy := `{"mcp":[{"name":"active","url":"https://a.example/mcp","enabled":true},{"name":"paused","url":"https://b.example/mcp","enabled":false}],"plugins":[{"id":"package","name":"Existing","enabled":true,"prompts":["keep"]}]}`
	if err := os.WriteFile(store.path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	settings := store.load()
	if len(settings.Plugins) != 3 || !slices.Equal(settings.Plugins[0].Prompts, []string{"keep"}) {
		t.Fatalf("existing package and legacy servers did not load: %+v", settings.Plugins)
	}
	active, paused := settings.Plugins[1], settings.Plugins[2]
	if !active.Enabled || active.Name != "active" || active.MCPURL != "https://a.example/mcp" ||
		paused.Enabled || paused.Name != "paused" || paused.MCPURL != "https://b.example/mcp" {
		t.Fatalf("legacy settings were not preserved: %+v %+v", active, paused)
	}
	if err := store.save(settings); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(store.path); err != nil || bytes.Contains(data, []byte(`"mcp":`)) {
		t.Fatalf("saved settings still contain legacy MCP entries: %s (%v)", data, err)
	}
	if loaded := store.load().Plugins; len(loaded) != 3 || loaded[1].key() != active.key() || loaded[2].Enabled {
		t.Fatalf("unexpected plugins after reload: %+v", loaded)
	}
}

func TestProviderSettingsMigrationAndSwitching(t *testing.T) {
	store := store{path: filepath.Join(t.TempDir(), "settings.json")}
	legacy := `{
		"provider":{"baseUrl":"https://proxy.example/v1","model":"custom","customModel":"proxy-model","effort":"low"},
		"providers":{"claude":{"baseUrl":"https://claude.example/v1","model":"proxy-claude"}}
	}`
	if err := os.WriteFile(store.path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	settings := store.load()
	if len(settings.Channels) != 2 {
		t.Fatalf("expected two migrated providers, got %+v", settings.Channels)
	}
	openai := settings.activeProvider()
	if openai.Protocol != protocolOpenAI || openai.BaseURL != "https://proxy.example/v1" ||
		openai.Model != "proxy-model" || openai.Effort != "low" || openai.secretID() != "openai" ||
		!slices.Contains(openai.Models, "proxy-model") {
		t.Fatalf("legacy provider loaded as %+v", openai)
	}
	settings.Channels[0].Enabled = false
	if err := store.save(settings); err != nil {
		t.Fatal(err)
	}
	loaded := store.load()
	claude := loaded.activeProvider()
	if loaded.Channels[0].Enabled || claude.Protocol != protocolClaude ||
		claude.BaseURL != "https://claude.example/v1" || claude.Model != "proxy-claude" || claude.secretID() != "claude" {
		t.Fatalf("unexpected providers after reload: %+v", loaded)
	}
}

func TestStoreAfterRename(t *testing.T) {
	root := t.TempDir()
	fresh := filepath.Join(root, "oneach", "settings.json")
	if got := settingsPath(root); got != fresh {
		t.Fatalf("new installation used %q", got)
	}
	legacy := store{path: filepath.Join(root, "onecha", "settings.json")}
	if err := legacy.save(Settings{LightTheme: true}); err != nil {
		t.Fatal(err)
	}
	if err := legacy.saveChat(&conversation{id: "demo", draft: "original draft"}); err != nil {
		t.Fatal(err)
	}
	if err := legacy.saveSecret("demo", "example"); err != nil {
		t.Fatal(err)
	}
	current := store{path: settingsPath(root)}
	if !current.load().LightTheme {
		t.Fatal("legacy settings missing")
	}
	if chats, err := current.loadHistory(nil); err != nil || len(chats) != 1 || chats[0].draft != "original draft" {
		t.Fatalf("legacy history: %v, %v", chats, err)
	}
	if data, err := os.ReadFile(current.secretPath("demo")); err != nil || string(data) != "example" {
		t.Fatalf("legacy secret unavailable: %v", err)
	}
	if err := os.Mkdir(filepath.Dir(fresh), 0700); err != nil {
		t.Fatal(err)
	}
	if settingsPath(root) != fresh || !legacy.load().LightTheme {
		t.Fatal("coexisting settings directories must remain independent")
	}
}
