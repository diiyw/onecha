package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestHistoryKeepsBackgroundReplyAndRestoresConversation(t *testing.T) {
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
	release := make(chan struct{})
	startAnswer := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			if r.Header.Get("Authorization") != "Bearer local-test" {
				t.Error("missing first provider key")
			}
			fmt.Fprint(w, `{"data":[{"id":"local-chat"}]}`)
			return
		case r.Method == http.MethodGet && r.URL.Path == "/second/models":
			if r.Header.Get("Authorization") != "Bearer second-test" {
				t.Error("missing second provider key")
			}
			fmt.Fprint(w, `{"data":[{"id":"local-chat"},{"id":"second-model"}]}`)
			return
		case r.Method == http.MethodPost && r.URL.Path == "/second/chat/completions":
			if r.Header.Get("Authorization") != "Bearer second-test" {
				t.Error("chat request did not use the selected provider's key")
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"**思考内容**\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-startAnswer:
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"**流式回复**\\n\\n\"}}]}\n\n")
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
			return
		}
		select {
		case <-release:
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"| 内容 |\\n| --- |\\n| 历史回复 |\"}}]}\n\ndata: [DONE]\n\n")
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	h := newDragHarness(t)
	typeText := func(id, value string) {
		t.Helper()
		if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: id, Kind: htmlui.EventInput, Value: value}); err != nil {
			t.Fatal(err)
		}
		h.pump()
	}
	markup := func(id string) string {
		t.Helper()
		node, ok := htmlui.NodeByID(h.world, h.page, id)
		if !ok {
			t.Fatal("missing", id)
		}
		value, err := node.Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	waitForMarkup := func(id, expected string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !strings.Contains(markup(id), expected) {
			if time.Now().After(deadline) {
				t.Fatalf("%s is missing %q: %s", id, expected, markup(id))
			}
			if err := h.runtime.Update(0.016); err != nil {
				t.Fatal(err)
			}
			h.pump()
			time.Sleep(time.Millisecond)
		}
	}
	addProvider := func(name, url, key string) {
		t.Helper()
		h.click("pick-model-custom")
		typeText("provider-name", name)
		typeText("base-url", url)
		typeText("api-key", key)
		h.click("fetch-models")
		deadline := time.Now().Add(3 * time.Second)
		for !strings.Contains(markup("provider-model-list"), "local-chat") {
			if time.Now().After(deadline) {
				t.Fatal("provider models did not load", markup("provider-status"))
			}
			if err := h.runtime.Update(0.016); err != nil {
				t.Fatal(err)
			}
			h.pump()
			time.Sleep(time.Millisecond)
		}
		h.click("save-provider")
		if !h.hidden("panel") || h.hidden("model-picker") {
			t.Fatal("saving did not return to model picker", markup("provider-status"))
		}
	}

	h.click("settings-scrim")
	h.click("model-trigger")
	addProvider("本地供应商", server.URL, "local-test")
	addProvider("第二供应商", server.URL+"/second/chat/completions", "second-test")
	picker := markup("model-list")
	if !strings.Contains(picker, "local-chat · 本地供应商") || !strings.Contains(picker, "local-chat · 第二供应商") {
		t.Fatal("picker lost a provider's model", picker)
	}
	h.click("pick-model-1") // The second provider also supplies "local-chat".
	h.click("model-close")
	typeText("prompt", "**第一句话**")
	h.click("send")
	const reasoningToggle, reasoningContent = "reasoning-toggle-0", "reasoning-toggle-0-content"
	if !h.hidden(reasoningContent) || !strings.Contains(markup(reasoningToggle), "正在思考") {
		t.Fatal("reasoning did not start collapsed", markup(reasoningToggle))
	}
	if !strings.Contains(markup("transcript"), "<strong>第一句话</strong>") {
		t.Fatal("user message was not rendered as Markdown")
	}
	h.click(reasoningToggle)
	waitForMarkup(reasoningContent, "<strong>思考内容</strong>")
	close(startAnswer)
	waitForMarkup("transcript", "<strong>流式回复</strong>")
	if h.hidden(reasoningContent) || !strings.Contains(markup(reasoningToggle), "已思考") {
		t.Fatal("the expanded reasoning panel did not switch to completed", markup(reasoningToggle))
	}
	h.click(reasoningToggle)
	if !h.hidden(reasoningContent) {
		t.Fatal("reasoning did not collapse")
	}
	h.click("open-history")
	list := markup("history-list")
	if !strings.Contains(list, "第一句话") {
		t.Fatalf("missing title: %s", list)
	}
	_, suffix, found := strings.Cut(list, `id="chat-`)
	if !found {
		t.Fatal("history entry has no action", list)
	}
	id, _, _ := strings.Cut(suffix, `"`)
	chatID := "chat-" + id
	if h.hidden("history-today") || !strings.Contains(markup("history-today"), chatID) {
		t.Fatal("new chat should be in today's group")
	}
	typeText("history-search", "不存在的聊天")
	if h.hidden("history-empty") || !h.hidden("history-today") {
		t.Fatal("unmatched history search should show an empty state")
	}
	typeText("history-search", "流式回复")
	if !h.hidden("history-empty") || !strings.Contains(markup("history-list"), chatID) {
		t.Fatal("history search should match reply text")
	}
	typeText("history-search", "")
	deleteID := "history-delete-" + id
	swipeChat := func(dx float32) {
		t.Helper()
		control, ok := htmlui.ControlByID(h.world, h.page, chatID)
		if !ok {
			t.Fatal("missing history chat control")
		}
		row, _ := htmlui.NodeByID(h.world, h.page, chatID)
		bounds, ok := row.Bounds()
		if !ok {
			t.Fatal("missing history chat bounds")
		}
		x, y := bounds.X+bounds.Width/2, bounds.Y+bounds.Height/2
		for _, event := range []scene.InputEvent{
			{Kind: scene.InputEventPress, Entity: control, X: x, Y: y},
			{Kind: scene.InputEventMove, Entity: control, X: x + dx, Y: y},
			{Kind: scene.InputEventRelease, Entity: control, X: x + dx, Y: y},
		} {
			if err := h.runtime.HandleInput(event); err != nil {
				t.Fatal(err)
			}
			h.pump()
		}
		h.click(chatID) // A release over the pressed control can also emit a click.
	}
	swipeChat(-64)
	if h.hidden(deleteID) || h.hidden("history-page") {
		t.Fatal("swiping left should reveal delete without opening the chat")
	}
	if err := h.runtime.HandleInput(scene.InputEvent{Kind: scene.InputEventKeyDown, Key: input.KeyEscape}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	if !h.hidden(deleteID) || h.hidden("history-page") {
		t.Fatal("Escape should close the row action")
	}
	h.click("new-chat")
	typeText("prompt", "未发送的草稿")
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(configDir, "onecha", "history", id+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "历史回复") && strings.Contains(string(data), `"type":"reasoning"`) && strings.Contains(string(data), `"type":"message"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background reply was not saved")
		}
		if err := h.runtime.Update(0.016); err != nil {
			t.Fatal(err)
		}
		h.pump()
		time.Sleep(time.Millisecond)
	}
	if got := markup("transcript"); strings.Contains(got, "历史回复") {
		t.Fatalf("reply appeared in new chat: %s", got)
	}
	h.click("open-history")
	h.click("chat-" + id)
	if got := markup("transcript"); !strings.Contains(got, "<td>历史回复</td>") || strings.Contains(got, "未发送的草稿") || !h.hidden(reasoningContent) {
		t.Fatal("wrong conversation", got)
	}
	h.click("open-history")
	h.click("new-chat")
	field, _ := htmlui.ControlByID(h.world, h.page, "prompt")
	if got := htmlui.ControlValue(h.world, field); got != "未发送的草稿" {
		t.Fatalf("restored draft = %q", got)
	}

	h.click("open-settings")
	h.click("open-providers")
	providers := markup("providers-list")
	toggleID := ""
	for button := range strings.SplitSeq(providers, "<button ") {
		tag, _, _ := strings.Cut(button, ">")
		if !strings.Contains(tag, `aria-label="第二供应商"`) {
			continue
		}
		_, suffix, ok := strings.Cut(tag, `id="provider-toggle-`)
		if ok {
			id, _, _ := strings.Cut(suffix, `"`)
			toggleID = "provider-toggle-" + id
			break
		}
	}
	if toggleID == "" {
		t.Fatal("missing provider switch", providers)
	}
	h.click(toggleID)
	if got := markup(toggleID); !strings.Contains(got, `aria-checked="false"`) {
		t.Fatal("provider switch did not turn off", got)
	}
	h.click("settings-scrim")
	h.click("model-trigger")
	if got := markup("model-list"); !strings.Contains(got, "本地供应商") || strings.Contains(got, "第二供应商") {
		t.Fatal("disabled provider still appears in model picker", got)
	}

	h = newDragHarness(t)
	h.click("open-providers")
	if got := markup(toggleID); !strings.Contains(got, `aria-checked="false"`) {
		t.Fatal("disabled state did not survive restart", got)
	}
	h.click(toggleID)
	if got := markup(toggleID); !strings.Contains(got, `aria-checked="true"`) {
		t.Fatal("provider switch did not turn back on", got)
	}
	h.click("back-settings")

	h.click("back-history")
	h.click("chat-" + id)
	if got := markup("transcript"); !strings.Contains(got, "第一句话") || !strings.Contains(got, "历史回复") {
		t.Fatal("conversation after restart", got)
	}
	h.click("open-history")
	swipeChat(-64)
	if h.hidden(deleteID) {
		t.Fatal("swiping left should reveal delete after restart")
	}
	path := filepath.Join(configDir, "onecha", "history", id+".jsonl")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("chat was removed before tapping delete: %v", err)
	}
	h.click(deleteID)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("deleted chat file still exists, stat error = %v", err)
	}
	if strings.Contains(markup("history-list"), "第一句话") {
		t.Fatal("deleted chat remained in history list")
	}
}
