package main

import (
	"bytes"
	"fmt"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func workspaceTestDir(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, home)
	}
	return filepath.Join(home, "Documents", "Oneach")
}

func TestWorkspaceDrawer(t *testing.T) {
	dir := workspaceTestDir(t)
	h := newDragHarness(t)
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](h.world)
	sync := func() {
		t.Helper()
		if err := ui.SyncSystem("").Run(h.world); err != nil {
			t.Fatal(err)
		}
	}
	click := func(id string) {
		t.Helper()
		if h.hidden(id) {
			t.Fatal("unexpected hidden", id)
		}
		h.click(id)
		sync()
	}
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
	input := func(id, value string) {
		t.Helper()
		field, ok := htmlui.ControlByID(h.world, h.page, id)
		if !ok || !htmlui.SetControlValue(h.world, field, value) {
			t.Fatal("field", id)
		}
		if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: id, Kind: htmlui.EventInput, Value: value}); err != nil {
			t.Fatal(err)
		}
		h.pump()
	}
	wait := func(id string) {
		t.Helper()
		for deadline := time.Now().Add(time.Second * 5); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			if err := h.runtime.Update(.016); err != nil {
				t.Fatal(err)
			}
			h.pump()
			sync()
			if !h.hidden(id) && !strings.Contains(markup("ws-status"), "正在处理") {
				return
			}
		}
		t.Fatal("timeout waiting for", id, markup("ws-status"))
	}
	checkBounds := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			n, _ := htmlui.NodeByID(h.world, h.page, id)
			r, ok := n.Bounds()
			if !ok || r.Width < 30 || r.Height < 30 || r.X < 0 || r.Y < 0 || r.X+r.Width > 421 || r.Y+r.Height > 901 {
				t.Fatalf("bad bounds %s: %+v", id, r)
			}
		}
	}
	click("back-history")
	checkBounds("open-workspace")
	click("open-workspace")
	checkBounds("ws-create", "ws-folder", "ws-import", "ws-reveal")
	if h.hidden("ws-empty") {
		t.Fatal(markup("ws-status"))
	}
	click("ws-create")
	input("ws-name", "test.md")
	input("ws-editor", "# 标题\n\n**内容**")
	click("ws-confirm")
	wait("ws-browser")
	checkBounds("ws-entry-0", "ws-more-0")
	click("ws-more-0")
	if h.hidden("ws-browser") || h.hidden("ws-tools") || h.hidden("ws-menu") || h.hidden("ws-menu-pdf") ||
		!strings.Contains(markup("ws-menu-pdf"), "另存为 PDF") || !strings.Contains(markup("ws-more-0"), `aria-expanded="true"`) {
		t.Fatal("expected Markdown context menu over the file list", markup("ws-menu"))
	}
	checkBounds("ws-menu", "ws-menu-pdf", "ws-delete")
	if h.top("ws-menu") < h.top("ws-more-0")+48 {
		t.Fatal("menu should open below the first row")
	}
	click("ws-menu-pdf")
	if !h.hidden("ws-menu") || !h.hidden("ws-menu-scrim") || h.hidden("ws-form") {
		t.Fatal("save form should replace the menu")
	}
	if field, ok := htmlui.ControlByID(h.world, h.page, "ws-name"); !ok || htmlui.ControlValue(h.world, field) != "test.pdf" {
		t.Fatal("expected PDF name from selected row")
	}
	input("ws-name", "via-menu")
	click("ws-confirm")
	wait("ws-browser")
	if data, err := os.ReadFile(filepath.Join(dir, "via-menu.pdf")); err != nil || !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatal(err, markup("ws-status"))
	}
	click("ws-entry-0")
	wait("ws-preview")
	checkBounds("ws-edit", "ws-toggle", "ws-pdf", "ws-save-as")
	if s := markup("ws-markdown"); !strings.Contains(s, "<h1>标题</h1>") || !strings.Contains(s, "<strong>内容</strong>") {
		t.Fatal(s)
	}
	click("ws-toggle")
	if h.hidden("ws-text") || !strings.Contains(markup("ws-text"), "**内容**") {
		t.Fatal("raw markdown not shown")
	}
	click("ws-options")
	if h.hidden("ws-preview") || h.hidden("ws-menu-pdf") || h.hidden("ws-menu") {
		t.Fatal("missing context menu over preview")
	}
	click("ws-menu-scrim")
	if h.hidden("ws-text") || !h.hidden("ws-menu") || !h.hidden("ws-menu-scrim") {
		t.Fatal("dismissing menu should preserve raw preview")
	}
	click("ws-save-as")
	input("ws-name", "other.txt")
	click("ws-confirm")
	wait("ws-browser")
	click("ws-entry-0")
	wait("ws-preview")
	if !h.hidden("ws-pdf") || h.hidden("ws-text") {
		t.Fatal("expected plain text preview")
	}
	click("ws-edit")
	if control, ok := htmlui.ControlByID(h.world, h.page, "ws-editor"); !ok || htmlui.ControlValue(h.world, control) != "# 标题\n\n**内容**" {
		t.Fatalf("missing original text, got %q", htmlui.ControlValue(h.world, control))
	}
	input("ws-editor", "new content")
	click("ws-confirm")
	wait("ws-browser")
	if data, err := os.ReadFile(filepath.Join(dir, "other.txt")); err != nil || string(data) != "new content" {
		t.Fatal(err, string(data))
	}
	click("ws-entry-1")
	wait("ws-preview")
	click("ws-pdf")
	if control, ok := htmlui.ControlByID(h.world, h.page, "ws-name"); !ok || htmlui.ControlValue(h.world, control) != "test.pdf" {
		t.Fatalf("incorrect PDF name %q", htmlui.ControlValue(h.world, control))
	}
	click("ws-confirm")
	wait("ws-browser")
	if data, err := os.ReadFile(filepath.Join(dir, "test.pdf")); err != nil || !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatal(err, markup("ws-status"))
	}
	click("ws-more-0")
	if !h.hidden("ws-menu-pdf") || h.hidden("ws-copy") {
		t.Fatal("unexpected plain text actions")
	}
	click("ws-delete")
	if _, err := os.Stat(filepath.Join(dir, "other.txt")); err != nil {
		t.Fatal("deleted before confirmation")
	}
	click("ws-confirm")
	wait("ws-browser")
	if _, err := os.Stat(filepath.Join(dir, "other.txt")); !os.IsNotExist(err) {
		t.Fatal("not deleted")
	}
	click("ws-folder")
	input("ws-name", "folder")
	click("ws-confirm")
	wait("ws-browser")
	click("ws-more-0")
	if !h.hidden("ws-menu-pdf") || !h.hidden("ws-copy") || !h.hidden("ws-export") || h.hidden("ws-rename") {
		t.Fatal("unexpected folder actions")
	}
	click("ws-back")
	click("ws-more-1")
	click("ws-rename")
	input("ws-name", "folder/doc.md")
	click("ws-confirm")
	wait("ws-browser")
	if !strings.Contains(markup("ws-list"), "doc.md") {
		t.Fatal(markup("ws-status"))
	}
	const svg = `<svg viewBox="0 0 200 60"><text x="10" y="40">工作空间</text></svg>`
	click("ws-create")
	input("ws-name", "chart.SVG")
	input("ws-editor", svg)
	click("ws-confirm")
	wait("ws-browser")
	click("ws-entry-0")
	wait("ws-preview")
	checkBounds("ws-image", "ws-edit", "ws-toggle", "ws-jpg", "ws-save-as")
	if h.hidden("ws-image") || !h.hidden("ws-text") || !h.hidden("ws-pdf") || !strings.Contains(markup("ws-jpg"), "转 JPG") {
		t.Fatal(markup("ws-preview"), markup("ws-file-tools"))
	}
	click("ws-toggle")
	if !h.hidden("ws-image") || h.hidden("ws-text") || !strings.Contains(markup("ws-text"), "工作空间") {
		t.Fatal(markup("ws-preview"))
	}
	click("ws-edit")
	if field, ok := htmlui.ControlByID(h.world, h.page, "ws-editor"); !ok || htmlui.ControlValue(h.world, field) != svg {
		t.Fatal("SVG editor must retain the original XML")
	}
	click("ws-cancel")
	click("ws-toggle")
	click("ws-jpg")
	if field, ok := htmlui.ControlByID(h.world, h.page, "ws-name"); !ok || htmlui.ControlValue(h.world, field) != "chart.jpg" {
		t.Fatal("expected JPG name from selected SVG")
	}
	click("ws-confirm")
	wait("ws-browser")
	click("ws-more-0")
	if !h.hidden("ws-menu-pdf") || !strings.Contains(markup("ws-menu-jpg"), "另存为 JPG") {
		t.Fatal(markup("ws-menu"))
	}
	click("ws-menu-jpg")
	click("ws-confirm")
	wait("ws-form")
	if !strings.Contains(markup("ws-status"), "已有同名") {
		t.Fatal("expected duplicate name warning", markup("ws-status"))
	}
	input("ws-name", "second")
	click("ws-confirm")
	wait("ws-browser")
	for _, name := range []string{"chart.jpg", "second.jpg"} {
		data, err := os.ReadFile(filepath.Join(dir, "folder", name))
		if err != nil {
			t.Fatal(err)
		}
		if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 200 || cfg.Height != 60 {
			t.Fatal(name, cfg, err)
		}
	}
	click("ws-entry-1")
	wait("ws-preview")
	if h.hidden("ws-image") || !h.hidden("ws-jpg") || !h.hidden("ws-toggle") || !h.hidden("ws-edit") {
		t.Fatal("unexpected JPG actions", markup("ws-file-tools"))
	}
	click("ws-back")
	click("ws-back")
	click("ws-back")
	if h.hidden("history-page") {
		t.Fatal("missing history")
	}
}

func TestWorkspaceMenuAfterScroll(t *testing.T) {
	dir := workspaceTestDir(t)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%02d.md", i)), []byte("# Note"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h := newDragHarness(t)
	h.click("back-history")
	h.click("open-workspace")
	list, _ := htmlui.NodeByID(h.world, h.page, "ws-scroll")
	area, ok := list.ScrollContainer()
	if !ok {
		t.Fatal("no workspace scroll area")
	}
	scroll := h.world.GetMut[scene.UIScroll](area)
	offset := scroll.ViewportSize.Y() - scroll.ContentSize.Y()
	scroll.Position[1] = offset
	htmlui.SyncScrollContent(h.world)
	h.click("ws-more-19")
	menu, _ := htmlui.NodeByID(h.world, h.page, "ws-menu")
	box, ok := menu.Bounds()
	buttonY := h.top("ws-more-19") + offset
	if !ok || box.Y < 0 || box.Y+box.Height > buttonY || buttonY-box.Y-box.Height > 8 {
		t.Fatalf("expected menu above scrolled button at %v, got %+v", buttonY, box)
	}
	if err := h.runtime.HandleInput(scene.InputEvent{Kind: scene.InputEventKeyDown, Key: input.KeyEscape}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	if !h.hidden("ws-menu") || h.hidden("ws-browser") || h.world.GetRef[scene.UIScroll](area).Position.Y() != offset {
		t.Fatal("Escape should dismiss just the menu and preserve the scroll position")
	}
}

func TestWorkspacePreviewFromChat(t *testing.T) {
	dir := workspaceTestDir(t)
	history := filepath.Join(modelContextConfigDir(t), "history")
	for _, folder := range []string{dir, history} {
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const name = "市政道路拓宽新建衔接段软土地基_期刊论文.md"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("# 论文摘要"), 0600); err != nil {
		t.Fatal(err)
	}
	records := `{"type":"meta","version":2}
{"type":"message","id":"0","role":"user","text":"写论文"}
{"type":"message","id":"1","role":"assistant"}
{"type":"text","id":"1","text":"论文已写好并保存为工作区文件：` + "`" + name + "`" + `（约 1.1 万字）。"}
`
	if err := os.WriteFile(filepath.Join(history, "paper.jsonl"), []byte(records), 0600); err != nil {
		t.Fatal(err)
	}
	h := newDragHarness(t)
	ui.RegisterRuntimeFeature[ui.AllWidgets](h.world)
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](h.world)
	h.click("back-history")
	h.click("chat-paper")
	state, frame := h.touchFrames()
	frame()
	point := func(match string) (float64, float64) {
		t.Helper()
		for _, label := range h.world.Query[scene.Text2D]().All {
			text := label.Ref()
			if strings.Contains(text.Value.String(), match) {
				r := text.Prelayout
				return r.OriginX + float64(r.Width)/2, r.OriginY + float64(r.Height)/2
			}
		}
		t.Fatal("missing text fragment", match)
		return 0, 0
	}
	// A tap on either line of the wrapped name should open the same file.
	_, firstY := point("市")
	_, lastY := point("刊")
	if firstY >= lastY {
		t.Fatal("expected a wrapped filename")
	}
	for _, fragment := range []string{"市", "刊"} {
		x, y := point(fragment)
		state.TouchStart(x, y)
		frame()
		state.TouchEnd(x, y)
		frame()
		if h.hidden("workspace-page") {
			t.Fatal("tap did not open workspace", fragment)
		}
		deadline := time.Now().Add(2 * time.Second)
		for h.hidden("ws-preview") && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
			frame()
		}
		node, _ := htmlui.NodeByID(h.world, h.page, "ws-markdown")
		s, _ := node.Serialize()
		if h.hidden("ws-preview") || h.hidden("ws-markdown") || !strings.Contains(s, "<h1>论文摘要</h1>") {
			t.Fatal("expected Markdown preview", s)
		}
		h.click("ws-back")
		frame()
		if !h.hidden("panel") {
			t.Fatal("back from a linked file should return to chat")
		}
	}
	x, y := point("刊")
	state.TouchStart(x, y)
	frame()
	time.Sleep(470 * time.Millisecond)
	frame()
	state.TouchEnd(x, y)
	frame()
	if h.hidden("selection-menu") || !h.hidden("panel") {
		t.Fatal("long press should select text without opening a preview")
	}
}
