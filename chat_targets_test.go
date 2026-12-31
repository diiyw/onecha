package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/onix-engine/onix/window"
	"github.com/onix-engine/onix/window/filedialog"
	"golang.org/x/image/tiff"
)

func openTargetChat(t *testing.T, records string) *dragHarness {
	t.Helper()
	history := filepath.Join(modelContextConfigDir(t), "history")
	if err := os.MkdirAll(history, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(history, "targets.jsonl"), []byte(records), 0600); err != nil {
		t.Fatal(err)
	}
	h := newDragHarness(t)
	ui.RegisterRuntimeFeature[ui.AllWidgets](h.world)
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](h.world)
	h.click("back-history")
	h.click("chat-targets")
	return h
}

func TestChatWebLinks(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("tests the xdg-open handoff")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("OPEN_LOG", filepath.Join(dir, "opened"))
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$OPEN_LOG\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	h := openTargetChat(t, `{"type":"meta","version":2}
{"type":"message","id":"0","role":"user","text":"http://example.org/path"}
{"type":"message","id":"1","role":"assistant"}
{"type":"text","id":"1","text":"[查看详情](https://example.com/a?x=1&y=2#part) [无效](https:///missing) [邮件](mailto:a@example.com) [其它](file:///tmp/test)"}
`)
	state, frame := h.touchFrames()
	frame()
	node, _ := htmlui.NodeByID(h.world, h.page, "transcript")
	markup, _ := node.Serialize()
	if strings.Count(markup, `id="web-link-`) != 2 {
		t.Fatal(markup)
	}
	var want string
	for _, tc := range []struct{ label, href string }{
		{"example.org", "http://example.org/path"},
		{"详", "https://example.com/a?x=1&y=2#part"},
	} {
		var x, y float64
		for _, label := range h.world.Query[scene.Text2D]().All {
			text := label.Ref()
			if strings.Contains(text.Value.String(), tc.label) {
				r := text.Prelayout
				x, y = r.OriginX+float64(r.Width)/2, r.OriginY+float64(r.Height)/2
				break
			}
		}
		if x == 0 {
			t.Fatal("missing label", tc.label)
		}
		state.TouchStart(x, y)
		frame()
		state.TouchEnd(x, y)
		frame()
		want += tc.href + "\n"
		for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
			got, _ := os.ReadFile(os.Getenv("OPEN_LOG"))
			if string(got) == want {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("browser got %q, want %q", got, want)
			}
		}
	}
}

func TestChatImagePreview(t *testing.T) {
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 900, 450))); err != nil {
		t.Fatal(err)
	}
	file := func(id string) string {
		return fmt.Sprintf(`{"Name":"%s.png","Image":true,"Data":"%s","ThumbURL":"attachment://%s"}`, id, base64.StdEncoding.EncodeToString(img.Bytes()), id)
	}
	h := openTargetChat(t, fmt.Sprintf(`{"type":"meta","version":2,"draft":"草稿"}
{"type":"message","id":"0","role":"user","files":[%s]}
{"type":"message","id":"1","role":"assistant","imageMode":true,"files":[%s]}
`, file("sent"), file("generated")))
	path := filepath.Join(t.TempDir(), "pending.tiff")
	var picked bytes.Buffer
	if err := tiff.Encode(&picked, image.NewRGBA(image.Rect(0, 0, 900, 450)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, picked.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	window.RegisterFileDialogBackend(func(_ *window.Context, _ window.FileDialogOptions) ([]string, error) {
		return []string{path}, nil
	})
	defer filedialog.Register()
	h.click("attach")
	h.click("attach-image")
	clock := scene.NewTime()
	h.world.InsertResource(clock)
	state, frame := h.touchFrames()
	advance := func() {
		clock.Set(time.Second, clock.Elapsed+time.Second, clock.Frame+1)
		frame()
		frame()
	}
	rect := func(id string) htmlui.Rect {
		t.Helper()
		n, ok := htmlui.NodeByID(h.world, h.page, id)
		r, visible := n.Bounds()
		if !ok || !visible || r.Width <= 0 || r.Height <= 0 {
			t.Fatal(id, r)
		}
		return r
	}
	advance()
	var pending string
	for deadline := time.Now().Add(2 * time.Second); pending == ""; time.Sleep(time.Millisecond) {
		frame()
		n, _ := htmlui.NodeByID(h.world, h.page, "attachments")
		markup, _ := n.Serialize()
		if _, tail, ok := strings.Cut(markup, `id="preview-image-`); ok {
			pending, _, _ = strings.Cut(tail, `"`)
		}
		if pending == "" && time.Now().After(deadline) {
			t.Fatal("no picked image", markup)
		}
	}
	for _, tc := range []struct{ id, name string }{{pending, "pending.tiff"}, {"sent", "sent.png"}, {"generated", "generated.png"}} {
		id := tc.id
		src := "attachment://" + id
		for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
			frame()
			surface := h.world.GetRef[htmlui.Surface](h.page)
			if tex, _ := surface.Images.Provider.ResolveHTMLImage(src, 96, 96); tex != nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("thumbnail timeout", id)
			}
		}
		advance()
		r := rect("preview-image-" + id)
		x, y := float64(r.X+r.Width/2), float64(r.Y+r.Height/2)
		state.TouchStart(x, y)
		frame()
		state.TouchEnd(x, y)
		frame()
		if h.hidden("workspace-page") {
			t.Fatal("tap missed", id, r)
		}
		for deadline := time.Now().Add(2 * time.Second); h.hidden("ws-preview") && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			frame()
		}
		advance()
		n, _ := htmlui.NodeByID(h.world, h.page, "ws-image")
		if alt, _ := n.Attribute("alt"); alt != tc.name || !h.hidden("ws-options") || !h.hidden("ws-file-tools") || h.hidden("ws-zoom") {
			t.Fatal("wrong image viewer", id, alt)
		}
		if _, ok := n.Attribute("style"); ok {
			t.Fatal("stale zoom")
		}
		h.click("ws-zoom-in")
		before := rect("ws-image")
		if before.Width/before.Height < 1.99 || before.Width/before.Height > 2.01 {
			t.Fatal("cropped image", before)
		}
		canvas := rect("ws-canvas")
		x, y = float64(canvas.X+canvas.Width/2), float64(canvas.Y+canvas.Height/2)
		state.TouchStart(x, y)
		frame()
		state.TouchMove(x+40, y)
		frame()
		state.TouchEnd(x+40, y)
		frame()
		if after := rect("ws-image"); after.X-before.X < 39 {
			t.Fatal("pan failed", before, after)
		}
		h.click("ws-back")
		advance()
		if !h.hidden("panel") {
			t.Fatal("back did not return to chat")
		}
	}
	field, _ := htmlui.ControlByID(h.world, h.page, "prompt")
	if got := htmlui.ControlValue(h.world, field); got != "草稿" {
		t.Fatal("draft changed", got)
	}
	h.click("remove-attachment://" + pending)
	if _, ok := htmlui.NodeByID(h.world, h.page, "preview-image-"+pending); ok {
		t.Fatal("remove failed")
	}
}
