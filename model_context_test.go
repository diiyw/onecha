package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	htmlui "github.com/onix-engine/onix/ui/html"
)

func modelContextConfigDir(t *testing.T) string {
	t.Helper()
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
	return filepath.Join(configDir, "onecha")
}

func TestModelContextSettings(t *testing.T) {
	settingsPath := filepath.Join(modelContextConfigDir(t), "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	const settings = `{"channels":[{"id":"one","name":"Test","enabled":true,"protocol":"openai","model":"morph/morph-v3-large","models":["morph/morph-v3-large","gpt-4o"]}]}`
	if err := os.WriteFile(settingsPath, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newDragHarness(t)
	h.click("open-chat-settings")
	if h.hidden("chat-settings-page") {
		t.Fatal("model context page is hidden")
	}
	setLimit := func(h *dragHarness, value string) {
		t.Helper()
		if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: "model-context-reserve", Kind: htmlui.EventInput, Value: value}); err != nil {
			t.Fatal(err)
		}
		h.pump()
		h.click("save-model-context")
	}
	setLimit(h, "-1")
	if h.hidden("model-context-status") {
		t.Fatal("negative reserve was accepted")
	}
	setLimit(h, "14000")
	if !h.hidden("chat-settings-page") {
		t.Fatal("saving the model context did not return to settings")
	}
	reopened := newDragHarness(t)
	reopened.click("open-chat-settings")
	field, ok := htmlui.ControlByID(reopened.world, reopened.page, "model-context-reserve")
	if !ok || htmlui.ControlValue(reopened.world, field) != "14000" {
		t.Fatal("saved model context was not restored")
	}
	setLimit(reopened, "")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "\"compaction\"") {
		t.Fatal("clearing the override did not restore the default")
	}
}

func TestCompactionStatusInTranscript(t *testing.T) {
	configDir := modelContextConfigDir(t)
	releaseSummary := make(chan struct{})
	releaseReply := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var response string
		switch {
		case strings.Contains(string(body), "Create a Markdown checkpoint"):
			select {
			case <-releaseSummary:
			case <-r.Context().Done():
				return
			}
			response = "Earlier context."
		case strings.Contains(string(body), "[Earlier conversation summary]"):
			select {
			case <-releaseReply:
			case <-r.Context().Done():
				return
			}
			response = "New reply."
		default:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"code":"context_length_exceeded"}}`)
			return
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\ndata: [DONE]\n\n", response)
	}))
	t.Cleanup(server.Close)
	settings := fmt.Sprintf(`{"channels":[{"id":"one","name":"Test","enabled":true,"protocol":"openai","baseUrl":%q,"model":"gpt-5.2","models":["gpt-5.2"]}]}`, server.URL)
	history := fmt.Sprintf("{\"type\":\"meta\",\"version\":2,\"updated\":\"2026-01-01T00:00:00Z\"}\n{\"type\":\"message\",\"id\":\"0\",\"role\":\"user\",\"text\":%q}\n", strings.Repeat("Older history. ", 200))
	for path, contents := range map[string]string{
		"settings.json":          settings,
		"history/existing.jsonl": history,
		fmt.Sprintf("secrets/%x", sha256.Sum256([]byte("one"))): "test-key",
	} {
		path = filepath.Join(configDir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	openChat := func(h *dragHarness) {
		h.click("back-history")
		h.click("chat-existing")
	}
	transcript := func(h *dragHarness) string {
		t.Helper()
		node, ok := htmlui.NodeByID(h.world, h.page, "transcript")
		if !ok {
			t.Fatal("missing transcript")
		}
		markup, err := node.Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return markup
	}
	waitFor := func(h *dragHarness, label string) string {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if err := h.runtime.Update(0.016); err != nil {
				t.Fatal(err)
			}
			h.pump()
			if markup := transcript(h); strings.Contains(markup, label) {
				return markup
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("transcript never showed %q", label)
		return ""
	}

	h := newDragHarness(t)
	openChat(h)
	if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: "prompt", Kind: htmlui.EventInput, Value: "Continue the conversation."}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	h.click("send")
	waitFor(h, "上下文正在压缩")
	close(releaseSummary)
	markup := waitFor(h, "已压缩完成")
	if strings.Contains(markup, "上下文正在压缩") {
		t.Fatal("running status remained after successful compaction")
	}
	close(releaseReply)
	markup = waitFor(h, "New reply.")
	if strings.Count(markup, "已压缩完成") != 1 {
		t.Fatal("the retry lost or duplicated the completion status")
	}
	reopened := newDragHarness(t)
	openChat(reopened)
	if !strings.Contains(transcript(reopened), "已压缩完成") {
		t.Fatal("the completion status was missing from restored history")
	}
}
