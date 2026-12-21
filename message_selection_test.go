package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestMessageTextSelection(t *testing.T) {
	dir := filepath.Join(modelContextConfigDir(t), "history")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	history := `{"type":"meta","version":2,"updated":"2026-01-01T00:00:00Z"}
{"type":"message","id":"0","role":"user","text":"Question **bold** 好的"}
{"type":"message","id":"1","role":"assistant","text":"**回**答 first word 👩‍💻 中文\n下一行 xxx\n\n- 气温 1～2 °C，全天阴雪\n- 上午小雪，下午中雪"}
`
	longReply := "Some earlier example\n\n" + strings.Repeat("example\n\n", 100) + "examine ending"
	reply, err := json.Marshal(map[string]string{"type": "message", "role": "assistant", "id": "2", "text": longReply})
	if err != nil {
		t.Fatal(err)
	}
	history += string(reply) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "existing.jsonl"), []byte(history), 0o600); err != nil {
		t.Fatal(err)
	}
	var clipboard string
	h := newDragHarnessWithHost(t, &module.Host{SetClipboardText: func(text string, done func(bool)) {
		clipboard = text
		done(true)
	}})
	w := h.world
	ui.RegisterRuntimeFeature[ui.AllWidgets](w)
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](w)
	h.click("back-history")
	h.click("chat-existing")
	h.click("theme-toggle")
	state, frame := h.touchFrames()
	frame()
	messages, _ := htmlui.NodeByID(w, h.page, "messages")
	area, _ := messages.ScrollContainer()
	bottom := w.GetRef[scene.UIScroll](area).Position
	if bottom.Y() >= 0 {
		t.Fatal("expected an overflowing transcript")
	}
	w.GetMut[scene.UIScroll](area).Position[1] = 0
	frame()
	bounds := func(id string) htmlui.Rect {
		t.Helper()
		n, _ := htmlui.NodeByID(w, h.page, id)
		box, ok := n.Bounds()
		if !ok {
			t.Fatal("missing layout", id)
		}
		return box
	}
	center := func(id string) (float64, float64) {
		r := bounds(id)
		return float64(r.X + r.Width/2), float64(r.Y + r.Height/2)
	}
	point := func(value string) (float64, float64) {
		for _, label := range w.Query[scene.Text2D]().All {
			text := label.Ref()
			if text.Value.String() == value {
				r := text.Prelayout
				return r.OriginX + float64(r.Width)/2, r.OriginY + float64(r.Height)/2 + float64(w.GetRef[scene.UIScroll](area).Position.Y())
			}
		}
		t.Fatal("missing text", value)
		return 0, 0
	}
	checkHighlights := func(value string, multiline bool) {
		t.Helper()
		viewport := bounds("messages")
		x, y := point(value)
		var rows int
		covered := false
		paint, ok := w.Get[*scene.UIPaintList2D](h.page)
		if !ok {
			t.Fatalf("missing highlight for %q at (%g, %g), scroll offset %v", value, x, y, w.GetRef[scene.UIScroll](area).Position)
		}
		for box := range paint.Boxes {
			fill := box.Shape.Fill
			if fill.A <= 0 || fill.A >= 1 {
				continue
			}
			r := htmlui.Rect{X: box.X, Y: box.Y, Width: box.Width, Height: box.Height}
			rows++
			if r.Y < viewport.Y-.01 || r.Y+r.Height > viewport.Y+viewport.Height+.01 {
				t.Errorf("selection %+v extends outside the transcript %+v", r, viewport)
			}
			if float32(x) >= r.X && float32(x) <= r.X+r.Width && float32(y) >= r.Y && float32(y) <= r.Y+r.Height {
				covered = true
			}
		}
		if !covered || multiline && rows < 2 {
			t.Errorf("missing highlight for %q at (%g, %g), got %d highlighted rows", value, x, y, rows)
		}
	}
	tap := func(id string) {
		t.Helper()
		x, y := center(id)
		state.TouchStart(x, y)
		frame()
		state.TouchEnd(x, y)
		frame()
		if id == "selection-copy" {
			// The clipboard completion is posted back to the UI asynchronously.
			deadline := time.Now().Add(time.Second)
			for !h.hidden("selection-menu") {
				if time.Now().After(deadline) {
					t.Fatal("selection did not close after copying")
				}
				time.Sleep(time.Millisecond)
				frame()
			}
		}
	}
	hold := func(value string) {
		t.Helper()
		x, y := point(value)
		state.TouchStart(x, y)
		frame()
		time.Sleep(470 * time.Millisecond)
		frame()
		if h.hidden("selection-menu") {
			t.Fatal("long press did not select", value)
		}
		state.TouchEnd(x, y)
		frame()
	}
	x, y := point("first")
	state.TouchStart(x, y)
	frame()
	state.TouchMove(x, y+24)
	frame()
	state.TouchEnd(x, y+24)
	frame()
	if !h.hidden("selection-menu") {
		t.Fatal("scroll gesture selected text")
	}
	hold("first")
	checkHighlights("first", false)
	// Scroll with a second touch away from the selection handles.
	state.TouchStart(300, 490)
	frame()
	state.TouchMove(300, 430)
	frame()
	state.TouchEnd(300, 430)
	frame()
	frame()
	if w.GetRef[scene.UIScroll](area).Position.Y() >= 0 {
		t.Fatal("selection prevented transcript scrolling")
	}
	checkHighlights("first", false)
	beforeWheel := w.GetRef[scene.UIScroll](area).Position
	state.MoveMouse(300, 430)
	state.ScrollMouse(0, -1)
	frame()
	frame()
	if w.GetRef[scene.UIScroll](area).Position == beforeWheel {
		t.Fatal("selection prevented wheel scrolling")
	}
	checkHighlights("first", false)
	w.GetMut[scene.UIScroll](area).Position = bottom
	frame()
	frame()
	if !h.hidden("selection-menu") || !h.hidden("selection-start") || !h.hidden("selection-end") {
		t.Fatal("offscreen selection controls remained visible")
	}
	w.GetMut[scene.UIScroll](area).Position[1] = 0
	frame()
	frame()
	checkHighlights("first", false)
	state.TouchStart(center("selection-end"))
	frame()
	x, y = point("中文")
	state.TouchMove(x+4, y)
	frame()
	state.TouchEnd(x+4, y)
	frame()
	checkHighlights("中文", false)
	tap("selection-copy")
	if clipboard != "first word 👩‍💻 中文" {
		t.Fatalf("partial copy = %q", clipboard)
	}
	frame()
	hold("阴")
	checkHighlights("阴", false)
	tap("selection-all")
	checkHighlights("午", true)
	tap("selection-copy")
	if !strings.Contains(clipboard, "全天阴雪") || !strings.Contains(clipboard, "下午中雪") {
		t.Fatalf("selected list = %q", clipboard)
	}
	frame()
	hold("Question")
	tap("selection-all")
	tap("selection-copy")
	if clipboard != "Question bold 好的" {
		t.Fatalf("user message = %q", clipboard)
	}
	w.GetMut[scene.UIScroll](area).Position = bottom
	frame()
	hold("examine")
	tap("selection-copy")
	if clipboard != "examine" {
		t.Fatalf("copy after scrolling = %q", clipboard)
	}
	frame()
	hold("ending")
	tap("selection-all")
	checkHighlights("ending", true)
	w.GetMut[scene.UIScroll](area).Position[1] = 0
	frame()
	frame()
	checkHighlights("earlier", true)
	tap("selection-copy")
	if clipboard != longReply {
		t.Fatalf("full reply = %q", clipboard)
	}
}

func (h *dragHarness) touchFrames() (*input.State, func()) {
	t, w := h.t, h.world
	state := input.NewState()
	w.InsertResource(state)
	camera := scene.SpawnCamera2D(w)
	w.GetMut[scene.Camera](camera).UpdateViewport(420, 900)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(scene.SyncGlobalTransformSystem("").Run(w))
	var touches ecs.MessageReader[scene.InputEvent]
	var clicks ecs.MessageReader[htmlui.Event]
	frame := func() {
		t.Helper()
		check(scene.SyncUIGlobalTransformSystem("").Run(w))
		check(scene.DispatchInputEvents2DSystem("").Run(w))
		check(ui.UpdateSystem("").Run(w))
		check(promptDragSystem().Run(w))
		for _, event := range touches.ReadInto(w, nil) {
			check(h.runtime.HandleInput(event))
		}
		for _, event := range clicks.ReadInto(w, nil) {
			check(h.runtime.HandleHTMLEvent(event))
		}
		check(h.runtime.Dispatch())
		check(h.runtime.Update(.016))
		check(scene.UIScrollSystem("").Run(w))
		check(ui.Sync(w))
		check(ui.SyncAfterLayout(w))
		h.runtime.SyncScopes()
		state.EndFrame()
	}
	return state, frame
}
