package main

import (
	"os"
	"strings"
	"testing"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/project"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestStatusBarInsetKeepsControlsBelowSystemIcons(t *testing.T) {
	h := newDragHarness(t)
	h.click("back-history")
	initialToolbar, initialHistory := h.top("toolbar"), h.top("history-head")
	for _, insets := range []struct{ top, keyboard float32 }{
		{0.04, 0}, {0.04, 0.4}, {0.06, 0}, {0, 0},
	} {
		if err := applyPageInsets(h.world, 900, insets.top, insets.keyboard); err != nil {
			t.Fatal(err)
		}
		h.pump()
		offset := 900 * insets.top
		if h.top("app") != 0 || h.top("drawer") != 0 || h.top("settings-scrim") != 0 {
			t.Fatal("backgrounds should extend behind the status bar")
		}
		if h.top("toolbar") != initialToolbar+offset || h.top("history-head") != initialHistory+offset {
			t.Fatalf("insets %+v: toolbar at %v, history at %v", insets, h.top("toolbar"), h.top("history-head"))
		}
	}
}

func TestProviderSheetFollowsKeyboard(t *testing.T) {
	h := newDragHarness(t)
	h.click("settings-scrim")
	h.click("model-trigger")
	h.click("pick-model-custom")
	bounds := func(id string) htmlui.Rect {
		t.Helper()
		node, _ := htmlui.NodeByID(h.world, h.page, id)
		box, ok := node.Bounds()
		if !ok {
			t.Fatal("missing layout for", id)
		}
		return box
	}
	field, _ := htmlui.ControlByID(h.world, h.page, "base-url")
	htmlui.SetControlValue(h.world, field, "https://example.com")
	h.world.InsertResource(&scene.InputFocus{Keyboard: field})
	initialSheet, initialSave := bounds("drawer"), bounds("save-provider")
	for _, overlap := range []float32{0.4, 0.5, 0, 0.4, 0} {
		if err := applyPageInsets(h.world, 900, 0, overlap); err != nil {
			t.Fatal(err)
		}
		h.pump()
		sheet, save := bounds("drawer"), bounds("save-provider")
		bottom := float32(900) * (1 - overlap)
		if sheet.Y+sheet.Height != bottom || sheet.Width != initialSheet.Width ||
			save.Y+save.Height > bottom || save.Height != initialSave.Height {
			t.Fatalf("overlap %v: sheet %+v, save %+v, visible bottom %v", overlap, sheet, save, bottom)
		}
		if overlap == 0 && (sheet != initialSheet || save != initialSave) {
			t.Fatal("sheet did not return to its original position", sheet, save)
		}
		current, _ := htmlui.ControlByID(h.world, h.page, "base-url")
		if current != field || htmlui.ControlValue(h.world, current) != "https://example.com" {
			t.Fatal("resizing lost provider input")
		}
		if overlap > 0 {
			content, _ := h.world.Get[htmlui.ScrollContent](field)
			scroll, _ := h.world.Get[scene.UIScroll](content.Area)
			top := content.Y + scroll.Position.Y()
			if top < 0 || top+bounds("base-url").Height > scroll.ViewportSize.Y() {
				t.Fatalf("focused field is clipped: field top %v, scroller %+v", top, scroll)
			}
		}
	}
}

func TestGlobalScrollbarStyle(t *testing.T) {
	h := newDragHarness(t)
	app, _ := htmlui.NodeByID(h.world, h.page, "app")
	for _, theme := range []struct {
		name  string
		thumb graphics.ColorRGBA
	}{
		{"dark", graphics.ColorFromRGB(0x56, 0x65, 0x7b)},
		{"light", graphics.ColorFromRGB(0x9a, 0xa9, 0xbd)},
	} {
		app.SetAttribute("data-theme", theme.name)
		h.pump()
		for _, id := range []string{
			"messages", "prompt", "retry-detail", "tool-detail", "model-results", "model-efforts",
			"history-scroll", "drawer-scroll", "chat-font-options", "provider-status", "ws-menu", "ws-editor",
		} {
			style, ok := htmlui.NodeScrollStyle(h.world, h.page, id)
			if !ok || style.Hidden || style.BarSize != 4 || !style.HasTrackColor || style.TrackColor.A != 0 ||
				!style.HasThumbColor || style.ThumbColor != theme.thumb {
				t.Errorf("%s theme scrollbar for #%s = %+v", theme.name, id, style)
			}
		}
	}
}

func TestPromptGrowsBeforeScrolling(t *testing.T) {
	h := newDragHarness(t)
	h.click("settings-scrim")
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](h.world)
	sync := func() {
		t.Helper()
		if err := ui.SyncSystem("").Run(h.world); err != nil {
			t.Fatal(err)
		}
	}
	sync()
	field, ok := htmlui.ControlByID(h.world, h.page, "prompt")
	if !ok {
		t.Fatal("missing prompt control")
	}
	check := func(value string, height float32, scrollbar bool) {
		t.Helper()
		if !htmlui.SetControlValue(h.world, field, value) {
			t.Fatal("could not update prompt value")
		}
		if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: "prompt", Kind: htmlui.EventInput, Value: value}); err != nil {
			t.Fatal(err)
		}
		h.pump()
		sync()
		prompt, _ := htmlui.NodeByID(h.world, h.page, "prompt")
		if box, ok := prompt.Bounds(); !ok || box.Height != height {
			t.Fatalf("prompt bounds = %+v, want height %v for %q", box, height, value)
		}
		for _, visual := range h.world.Query2[htmlui.ControlVisual, scene.Size2D]().All {
			ref := visual.A.Ref()
			if ref.Control == field && ref.Kind == htmlui.ControlVisualScrollTrackVertical {
				if (visual.B.Ref().Height > 0) != scrollbar {
					t.Fatalf("scrollbar height = %v, want visible = %v for %q", visual.B.Ref().Height, scrollbar, value)
				}
				return
			}
		}
		t.Fatal("missing prompt scrollbar")
	}
	check("", 52, false)
	check("第一行\n", 62, false)
	check(strings.Repeat("一\n", 4)+"五", 128, false)
	check(strings.Repeat("一\n", 5)+"六", 128, true)
	check(strings.Repeat("换", 45), 62, false)
	check("一行", 52, false)
}

func TestTranscriptScrollsExistingReasoningWhenReplyFirstOverflows(t *testing.T) {
	h := newDragHarness(t)
	h.click("settings-scrim")
	node := func(id string) htmlui.Node {
		t.Helper()
		n, ok := htmlui.NodeByID(h.world, h.page, id)
		if !ok {
			t.Fatal("missing", id)
		}
		return n
	}
	assertScrollbar := func(visible bool) ecs.Entity {
		t.Helper()
		if err := syncTranscriptScrollbarVisibility(&ecs.SystemContext{World: h.world}); err != nil {
			t.Fatal(err)
		}
		area, ok := node("messages").ScrollContainer()
		if !ok {
			t.Fatal("missing transcript scroll container")
		}
		for _, bar := range h.world.Query2[htmlui.ScrollbarPart, scene.Visibility]().All {
			part := bar.A.Ref()
			if part.Axis == htmlui.ScrollbarVertical && part.Kind == htmlui.ScrollbarThumb && part.Area == area {
				if got := bar.B.Ref().Visible; got != visible {
					t.Errorf("vertical transcript scrollbar visible = %v, want %v", got, visible)
				}
				return area
			}
		}
		t.Error("missing transcript scrollbar thumb")
		return area
	}
	assertScrollbar(false)
	transcript := node("transcript")
	node("empty").SetHidden(true)
	reasoning := node("tpl-reasoning").Clone()
	reasoning.RemoveAttribute("id")
	reasoning.SetHidden(false)
	toggle, _ := reasoning.FindByID("reasoning-toggle")
	toggle.SetAttribute("id", "test-reasoning-toggle")
	reply := node("tpl-message-text").Clone()
	reply.RemoveAttribute("id")
	reply.SetHidden(false)
	reply.SetAttribute("style", "white-space: pre-wrap")
	reply.SetText("Short reply")
	if !transcript.Append(reasoning) || !transcript.Append(reply) {
		t.Fatal("could not append transcript parts")
	}
	h.pump()
	assertScrollbar(false)
	toggleY := func() float32 {
		t.Helper()
		control, ok := htmlui.ControlByID(h.world, h.page, "test-reasoning-toggle")
		if !ok {
			t.Fatal("missing rendered reasoning toggle")
		}
		return h.world.GetRef[scene.UITransform](control).Translation.Y.Value
	}
	before := toggleY()
	reply.SetText(strings.Repeat("Streaming reply\n", 36) + "Last line")
	h.pump()
	area := assertScrollbar(true)
	scroll := h.world.GetMut[scene.UIScroll](area)
	offset := scroll.ViewportSize.Y() - scroll.ContentSize.Y()
	if offset >= 0 {
		t.Fatal("reply must overflow the transcript viewport")
	}
	scroll.Position[1] = offset
	htmlui.SyncScrollContent(h.world)
	if after := toggleY(); after != before+offset {
		t.Fatalf("reasoning toggle Y = %v, want %v after scrolling %v", after, before+offset, offset)
	}
	transcript.Clear()
	node("empty").SetHidden(false)
	h.pump()
	assertScrollbar(false)
}

func newSheetHarness(t *testing.T, vh float32) (*ecs.World, ecs.Entity) {
	t.Helper()
	source := os.DirFS(".")
	plan, err := project.CompileProject(source, ".")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := OnixRegistry()
	if err != nil {
		t.Fatal(err)
	}
	world := ecs.NewWorld()
	runtime, err := module.New[OnixContentProfile](world, plan, registry, OnixModuleOptions(source))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	if _, err := runtime.Manager().StartEntry(); err != nil {
		t.Fatal(err)
	}
	world.InsertResource(scene.ViewportSize{Width: 420, Height: vh})
	sync := func() {
		for i := 0; i < 3; i++ {
			if err := htmlui.Sync(world); err != nil {
				t.Fatal(err)
			}
		}
	}
	sync()
	var page ecs.Entity
	for entity := range world.Query[htmlui.Surface]().All {
		page = entity
	}
	if page == 0 {
		t.Fatal("no surface")
	}
	for _, id := range []string{"open-history", "open-settings"} {
		if err := runtime.HandleHTMLEvent(htmlui.Event{Entity: page, ID: id, Kind: htmlui.EventClick}); err != nil {
			t.Fatal(err)
		}
		if err := runtime.Dispatch(); err != nil {
			t.Fatal(err)
		}
		sync()
	}
	return world, page
}

// TestGrabBarIsOutsideScroller: the grab bar must not sit inside a scroll
// viewport, or a touch drag on it is cancelled before the module sees it.
func TestGrabBarIsOutsideScroller(t *testing.T) {
	world, page := newSheetHarness(t, 700)
	node, ok := htmlui.NodeByID(world, page, "drawer-grab")
	if !ok {
		t.Fatal("no drawer-grab")
	}
	bar, ok := node.Bounds()
	if !ok {
		t.Fatal("drawer-grab has no bounds")
	}
	scrollNode, ok := htmlui.NodeByID(world, page, "drawer-scroll")
	if !ok {
		t.Fatal("no drawer-scroll")
	}
	area, ok := scrollNode.Bounds()
	if !ok {
		t.Fatal("drawer-scroll has no bounds")
	}
	t.Logf("grab bar  %v", bar)
	t.Logf("scroller  %v", area)
	if bar.Y+bar.Height > area.Y+0.5 {
		t.Fatalf("grab bar overlaps the scroller (bar bottom %v > scroller top %v): touch drags on the bar would scroll instead of closing", bar.Y+bar.Height, area.Y)
	}
}

func TestPromptDragScroll(t *testing.T) {
	h := newDragHarness(t)
	h.click("settings-scrim")
	w := h.world
	ui.RegisterRuntimeFeature[ui.AllWidgets](w)
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](w)
	state, frame := h.touchFrames()
	frame()
	id, _ := htmlui.ControlByID(w, h.page, "prompt")
	setPrompt := func(value string) htmlui.Rect {
		t.Helper()
		htmlui.SetControlValue(w, id, value)
		if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: "prompt", Kind: htmlui.EventInput, Value: value}); err != nil {
			t.Fatal(err)
		}
		frame()
		frame()
		prompt, _ := htmlui.NodeByID(w, h.page, "prompt")
		box, _ := prompt.Bounds()
		return box
	}
	box := setPrompt(strings.Repeat("一二三四五六七八九十\n", 12))
	x, y := float64(box.X+40), float64(box.Y+box.Height/2)
	scroll := func() float32 { return w.GetRef[ui.Textarea](id).ScrollY }
	check := func(want float32) {
		t.Helper()
		field := w.GetRef[ui.TextField](id)
		if field.Caret != field.Anchor || scroll() != want {
			t.Fatalf("scroll = %v, want %v, selection = %d:%d", scroll(), want, field.Anchor, field.Caret)
		}
	}
	state.TouchStart(x, y)
	frame()
	start := scroll()
	state.TouchMove(x+10, y-3)
	frame()
	check(start)
	state.TouchMove(x+20, y-36)
	frame()
	check(start + 36)
	state.TouchMove(x+20, y-14)
	frame()
	check(start + 14)
	state.TouchEnd(x+20, y-14)
	frame()
	check(start + 14)
	state.TouchStart(x, y)
	frame()
	state.TouchMove(x, y+50)
	frame()
	check(0)
	state.TouchEnd(x, y+50)
	frame()
	check(0)
	caret := w.GetRef[ui.TextField](id).Caret
	state.TouchStart(x+50, y-20)
	frame()
	state.TouchEnd(x+50, y-20)
	frame()
	check(0)
	if field := w.GetRef[ui.TextField](id); !field.Focused || field.Caret == caret {
		t.Fatal("tap after a drag did not position the caret")
	}

	// Press and motion can reach the UI together in one frame.
	state.PressMouse(input.MouseLeft, x, y)
	state.MoveMouse(x+10, y-30)
	frame()
	check(30)
	state.ReleaseMouse(input.MouseLeft, x+10, y-40)
	frame()
	check(40)

	// The scrollbar thumb moves in the opposite direction from the text.
	barX, barY := float64(box.X+box.Width-2), float64(box.Y+25)
	state.TouchStart(barX, barY)
	frame()
	state.TouchMove(barX, barY+20)
	frame()
	if scroll() <= 40 {
		t.Fatalf("dragging scrollbar down did not increase offset: %v", scroll())
	}
	state.TouchEnd(barX, barY+20)
	frame()

	box = setPrompt("一二三四五六七八九十")
	y = float64(box.Y + box.Height/2)
	state.PressMouse(input.MouseLeft, x, y)
	frame()
	state.MoveMouse(x+50, y)
	frame()
	state.ReleaseMouse(input.MouseLeft, x+50, y)
	frame()
	if field := w.GetRef[ui.TextField](id); field.Anchor == field.Caret || scroll() != 0 {
		t.Fatal("drag selection should still work when the draft fits")
	}
}
