package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestChatFontSize(t *testing.T) {
	dir := filepath.Join(modelContextConfigDir(t), "history")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const history = `{"type":"meta","version":2,"updated":"2026-01-01T00:00:00Z"}
{"type":"message","id":"0","role":"user","text":"Question"}
{"type":"message","id":"1","role":"assistant","text":"Answer"}
`
	if err := os.WriteFile(filepath.Join(dir, "existing.jsonl"), []byte(history), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newDragHarness(t)
	ui.RegisterRuntimeFeature[ui.AllWidgets](h.world)
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](h.world)
	h.click("back-history")
	h.click("chat-existing")
	draft := strings.Repeat("hello world ", 10)
	prompt, ok := htmlui.ControlByID(h.world, h.page, "prompt")
	if !ok || !htmlui.SetControlValue(h.world, prompt, draft) {
		t.Fatal("could not enter draft")
	}
	if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: "prompt", Kind: htmlui.EventInput, Value: draft}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	h.click("open-history")
	h.click("open-settings")
	h.click("open-chat-settings")
	checkSize := func(size string, messageSize, draftSize float64) {
		t.Helper()
		button, _ := htmlui.NodeByID(h.world, h.page, "chat-font-"+size)
		if selected, _ := button.Attribute("aria-pressed"); selected != "true" {
			t.Fatalf("%s was not selected", size)
		}
		want := map[string]float64{"Question": messageSize, "Answer": messageSize, draft: draftSize}
		for entity := range h.world.Query[scene.Text2D]().All {
			label, _ := h.world.Get[scene.Text2D](entity)
			if px, ok := want[label.Value.String()]; ok {
				if label.FontSize != px || label.LineHeight <= float32(px) {
					t.Errorf("%s: %q font size %v, line height %v, want %vpx with leading", size, label.Value.String(), label.FontSize, label.LineHeight, px)
				}
				delete(want, label.Value.String())
			}
		}
		if len(want) != 0 {
			t.Fatalf("missing text after choosing %s: %v", size, want)
		}
	}
	checkSize("standard", 15, 14)
	h.click("chat-font-small")
	checkSize("small", 13, 13)
	node, _ := htmlui.NodeByID(h.world, h.page, "prompt")
	smallRows, _ := node.Attribute("rows")
	h.click("chat-font-large")
	checkSize("large", 18, 18)
	h.click("chat-font-xl")
	checkSize("xl", 21, 21)
	if rows, _ := node.Attribute("rows"); rows <= smallRows {
		t.Fatalf("draft did not reflow, small=%s rows, xl=%s rows", smallRows, rows)
	}

	reopened := newDragHarness(t)
	reopened.click("open-chat-settings")
	button, _ := htmlui.NodeByID(reopened.world, reopened.page, "chat-font-xl")
	if selected, _ := button.Attribute("aria-pressed"); selected != "true" {
		t.Fatal("chat font size was not restored")
	}
}
