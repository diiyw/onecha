package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestInterfaceLanguage(t *testing.T) {
	sandbox := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", sandbox)
	case "darwin":
		t.Setenv("HOME", sandbox)
	default:
		t.Setenv("XDG_CONFIG_HOME", sandbox)
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(configDir, "onecha", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"lightTheme":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	check := func(h *dragHarness, id, want string) {
		t.Helper()
		node, ok := htmlui.NodeByID(h.world, h.page, id)
		if !ok {
			t.Fatalf("missing node %s", id)
		}
		markup, err := node.Serialize()
		if err != nil || !strings.Contains(markup, want) {
			t.Fatalf("%s = %s (%v), want %q", id, markup, err, want)
		}
	}
	h := newDragHarness(t)
	check(h, "settings-chat-name", ">聊天<")
	h.click("open-chat-settings")
	check(h, "chat-settings-heading", ">聊天<")
	check(h, "model-context-heading", ">上下文压缩<")
	h.click("back-chat-settings")
	check(h, "settings-language-current", ">简体中文<")
	h.click("settings-scrim")
	const draft = "保留草稿"
	prompt, ok := htmlui.ControlByID(h.world, h.page, "prompt")
	if !ok || !htmlui.SetControlValue(h.world, prompt, draft) {
		t.Fatal("could not enter a draft")
	}
	if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: "prompt", Kind: htmlui.EventInput, Value: draft}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	h.click("open-history")
	h.click("open-settings")
	h.click("open-language")
	check(h, "language-zh-CN", `aria-pressed="true"`)
	h.click("language-en")
	check(h, "language-en", `aria-pressed="true"`)
	check(h, "drawer", `aria-label="Language"`)
	check(h, "document", `lang="en"`)
	check(h, "prompt", `placeholder="Enter a message…"`)
	check(h, "theme-toggle", `aria-label="Switch to dark theme"`)
	h.click("back-language-settings")
	check(h, "settings-language-current", ">English<")
	check(h, "settings-chat-name", ">Chat<")
	h.click("open-chat-settings")
	check(h, "drawer", `aria-label="Chat"`)
	check(h, "model-context-heading", ">Context compaction<")
	check(h, "model-context-status", ">No models available<")
	h.click("back-chat-settings")
	h.click("open-providers")
	h.click("open-provider-form")
	h.click("fetch-models")
	check(h, "provider-status", ">Enter a provider name<")
	h.click("cancel-provider")
	h.click("settings-scrim")
	h.click("model-trigger")
	check(h, "model-empty", ">No models available<")
	prompt, ok = htmlui.ControlByID(h.world, h.page, "prompt")
	if got := htmlui.ControlValue(h.world, prompt); !ok || got != draft {
		t.Fatalf("draft after switching language = %q, want %q", got, draft)
	}
	h.click("model-trigger")
	h.click("open-history")
	check(h, "history-empty", ">No chats yet<")

	reopened := newDragHarness(t)
	check(reopened, "settings-language-current", ">English<")
	check(reopened, "theme-toggle", `aria-label="Switch to dark theme"`)
	reopened.click("open-language")
	reopened.click("language-zh-CN")
	check(reopened, "prompt", `placeholder="输入消息…"`)
}
