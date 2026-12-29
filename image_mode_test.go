package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/onix-engine/onix/window"
	"github.com/onix-engine/onix/window/filedialog"
)

func TestImageModeConversation(t *testing.T) {
	dir, workspace := modelContextConfigDir(t), t.TempDir()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/images/generations":
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), "取消测试") {
				close(started)
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
					t.Error("generation was not cancelled")
				}
				return
			}
			if strings.TrimSpace(string(body)) != `{"model":"gpt-image-1","prompt":"画一只猫"}` {
				t.Errorf("unexpected generation request %s", body)
			}
			fmt.Fprintf(w, `{"data":[{"b64_json":"%s"}]}`, base64.StdEncoding.EncodeToString(img.Bytes()))
		case "/images/edits":
			file, _, err := r.FormFile("image")
			if err != nil {
				t.Error(err)
				return
			}
			defer file.Close()
			data, _ := io.ReadAll(file)
			if !bytes.Equal(data, img.Bytes()) || r.FormValue("prompt") != "换个背景" {
				t.Error("reference or edit prompt changed")
			}
			fmt.Fprint(w, `{"data":[]}`)
		case "/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), "画一只猫") || strings.Contains(string(body), "base64") || !strings.Contains(string(body), "聊天") {
				t.Error("unexpected chat context", string(body))
			}
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"chat reply\"}}]}\n\ndata: [DONE]\n\n")
		default:
			t.Error("unexpected path", r.URL)
		}
	}))
	defer server.Close()
	if err := os.MkdirAll(filepath.Join(dir, "secrets"), 0700); err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf(`{"fileRoots":[%q],"channels":[{"id":"one","name":"Local","enabled":true,"protocol":"openai","baseUrl":%q,"model":"gpt-4o","models":["gpt-4o","gpt-image-1","gemini-2.5-flash-image"],"effort":"high"}]}`, workspace, server.URL)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets", fmt.Sprintf("%x", sha256.Sum256([]byte("one")))), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	h := newDragHarness(t)
	markup := func(id string) string {
		t.Helper()
		node, ok := htmlui.NodeByID(h.world, h.page, id)
		if !ok {
			t.Fatal("missing", id)
		}
		s, err := node.Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	typeText := func(id, value string) {
		t.Helper()
		if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: id, Kind: htmlui.EventInput, Value: value}); err != nil {
			t.Fatal(err)
		}
		h.pump()
	}
	waitFor := func(id, part string) {
		t.Helper()
		for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			if err := h.runtime.Update(.016); err != nil {
				t.Fatal(err)
			}
			h.pump()
			if strings.Contains(markup(id), part) {
				return
			}
		}
		t.Fatal("waiting for", part, markup(id))
	}
	h.click("settings-scrim")
	h.click("model-trigger")
	typeText("model-search", "生图")
	if list := markup("model-list"); strings.Contains(list, "gpt-4o") || !strings.Contains(list, "gpt-image-1") || !strings.Contains(list, "gemini-2.5-flash-image") {
		t.Fatal(list)
	}
	h.click("pick-model-0")
	if label := markup("image-mode-label"); !strings.Contains(label, "icon://image-sparkle-active") || !strings.Contains(label, `aria-label="生成图片"`) {
		t.Fatal(label)
	}
	if !h.hidden("model-picker") || h.hidden("image-mode-label") || !h.hidden("approval-anchor") || !h.hidden("effort-label") || !strings.Contains(markup("prompt"), "描述") {
		t.Fatal("unexpected generation composer", markup("composer"))
	}
	typeText("prompt", "画一只猫")
	h.click("send")
	if !strings.Contains(markup("transcript"), "正在生成图片") || h.hidden("stop") {
		t.Fatal(markup("transcript"))
	}
	waitFor("transcript", "generated-save-")
	transcript := markup("transcript")
	_, after, _ := strings.Cut(transcript, `id="generated-save-`)
	id, _, ok := strings.Cut(after, `"`)
	if !ok || id == "" || !strings.Contains(transcript, "attachment://"+id) || strings.Contains(transcript, "深度分析") {
		t.Fatal(transcript)
	}
	h.click("generated-save-" + id)
	waitFor("ws-image", "attachment://workspace")
	saved, err := filepath.Glob(filepath.Join(workspace, "*.png"))
	if err != nil || len(saved) != 1 {
		t.Fatal("saved files", saved, err)
	}
	if b, err := os.ReadFile(saved[0]); err != nil || !bytes.Equal(b, img.Bytes()) {
		t.Fatal("did not save the original", err)
	}
	h.click("ws-back")
	records, err := filepath.Glob(filepath.Join(dir, "history", "*.jsonl"))
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	h = newDragHarness(t)
	h.click("back-history")
	h.click("chat-" + strings.TrimSuffix(filepath.Base(records[0]), ".jsonl"))
	if !strings.Contains(markup("transcript"), "attachment://"+id) || h.hidden("image-mode-label") {
		t.Fatal("missing generated image on reopen", markup("transcript"))
	}
	window.RegisterFileDialogBackend(func(_ *window.Context, options window.FileDialogOptions) ([]string, error) {
		if len(options.Filters) != 0 {
			t.Error("reference images must not be restricted by extension")
		}
		return saved, nil
	})
	defer filedialog.Register()
	h.click("attach")
	waitFor("attachments", filepath.Base(saved[0]))
	_, after, _ = strings.Cut(markup("attachments"), `id="remove-`)
	remove, _, _ := strings.Cut(after, `"`)
	h.click("remove-" + remove)
	if strings.Contains(markup("attachments"), filepath.Base(saved[0])) {
		t.Fatal("could not remove the picked reference")
	}
	h.click("generated-reference-" + id)
	if !strings.Contains(markup("attachments"), filepath.Base(saved[0])) {
		t.Fatal(markup("attachments"))
	}
	typeText("prompt", "换个背景")
	h.click("send")
	waitFor("transcript", "模型没有返回图片")
	typeText("prompt", "取消测试")
	h.click("send")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("generation did not start")
	}
	h.click("stop")
	waitFor("transcript", "（已停止）")
	if strings.Contains(markup("transcript"), "正在生成图片") || !h.hidden("stop") {
		t.Fatal("busy after cancellation", markup("transcript"))
	}
	h.click("model-trigger")
	h.click("pick-model-2")
	if button := markup("image-mode"); h.hidden("image-mode") || !strings.Contains(button, `aria-pressed="true"`) || !strings.Contains(button, "icon://image-sparkle-active") {
		t.Fatal(markup("composer"))
	}
	h.click("image-mode")
	if button := markup("image-mode"); !strings.Contains(button, `src="icon://image-sparkle"`) || !strings.Contains(button, `aria-pressed="false"`) {
		t.Fatal(button)
	}
	if h.hidden("approval-anchor") || !strings.Contains(markup("prompt"), "输入消息") {
		t.Fatal("could not switch back to chat", markup("composer"))
	}
	typeText("prompt", "聊天")
	h.click("send")
	waitFor("transcript", "chat reply")
}
