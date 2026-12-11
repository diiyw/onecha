package main

import (
	"os"
	"testing"
	"time"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/project"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type dragHarness struct {
	t       *testing.T
	world   *ecs.World
	runtime *module.Runtime
	page    ecs.Entity
}

func newDragHarness(t *testing.T) *dragHarness {
	t.Helper()
	return newDragHarnessWithHost(t, nil)
}

func newDragHarnessWithHost(t *testing.T, host *module.Host) *dragHarness {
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
	world.InsertResource(scene.ViewportSize{Width: 420, Height: 900})
	options := OnixModuleOptions(source)
	options.Host = host
	runtime, err := module.New[OnixContentProfile](world, plan, registry, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := runtime.Manager().StartEntry(); err != nil {
		t.Fatal(err)
	}
	if err := htmlui.Sync(world); err != nil {
		t.Fatal(err)
	}
	h := &dragHarness{t: t, world: world, runtime: runtime}
	for entity := range world.Query[htmlui.Surface]().All {
		h.page = entity
	}
	if h.page == 0 {
		t.Fatal("no surface")
	}
	h.click("open-history")
	h.click("open-settings")
	return h
}

func (h *dragHarness) click(id string) {
	h.t.Helper()
	if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: id, Kind: htmlui.EventClick}); err != nil {
		h.t.Fatal(err)
	}
	h.pump()
}

func (h *dragHarness) pump() {
	h.t.Helper()
	if err := h.runtime.Dispatch(); err != nil {
		h.t.Fatal(err)
	}
	if err := htmlui.Sync(h.world); err != nil {
		h.t.Fatal(err)
	}
}

func (h *dragHarness) pointer(kind scene.InputEventKind, y float32) {
	h.t.Helper()
	h.queuePointer(kind, y)
	h.pump()
}

func (h *dragHarness) queuePointer(kind scene.InputEventKind, y float32) {
	h.t.Helper()
	// Deliver to the grab bar's own control entity, which is what real
	// hit-testing produces for a press on the bar.
	entity, ok := htmlui.ControlByID(h.world, h.page, "drawer-grab")
	if !ok {
		// list which controls exist, to see whether the button is hidden
		n, _ := htmlui.NodeByID(h.world, h.page, "drawer-grab")
		m, _ := n.Serialize()
		h.t.Log("drawer-grab markup:", m)
		sn, _ := htmlui.NodeByID(h.world, h.page, "panel")
		sm, _ := sn.Serialize()
		h.t.Log("settings hidden?", containsHidden(sm))
		if b, ok := n.Bounds(); ok {
			h.t.Log("drawer-grab bounds:", b)
		} else {
			h.t.Log("drawer-grab bounds: NONE")
		}
		if b, ok := sn.Bounds(); ok {
			h.t.Log("settings bounds:", b)
		} else {
			h.t.Log("settings bounds: NONE")
		}
		h.t.Fatal("no control entity for drawer-grab")
	}
	if err := h.runtime.HandleInput(scene.InputEvent{Kind: kind, X: 210, Y: y, Entity: entity}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *dragHarness) hidden(id string) bool {
	h.t.Helper()
	node, ok := htmlui.NodeByID(h.world, h.page, id)
	if !ok {
		h.t.Fatal("missing node", id)
	}
	markup, err := node.Serialize()
	if err != nil {
		h.t.Fatal(err)
	}
	return containsHidden(markup)
}

func (h *dragHarness) top(id string) float32 {
	h.t.Helper()
	node, ok := htmlui.NodeByID(h.world, h.page, id)
	if !ok {
		h.t.Fatal("missing node", id)
	}
	bounds, ok := node.Bounds()
	if !ok {
		h.t.Fatal("no layout bounds for", id)
	}
	return bounds.Y
}

// TestDragSlowSmallSpringsBack: a short slow drag must not close the sheet.
func TestDragSlowSmallSpringsBack(t *testing.T) {
	h := newDragHarness(t)
	start := make(map[string]float32)
	for _, id := range []string{"drawer", "drawer-grab", "drawer-bar", "drawer-scroll", "drawer-head", "open-providers"} {
		start[id] = h.top(id)
	}
	h.pointer(scene.InputEventPress, 190)
	h.pointer(scene.InputEventMove, 205)
	h.pointer(scene.InputEventMove, 215)
	for id, y := range start {
		if dy := h.top(id) - y; dy != 25 {
			t.Errorf("%s moved %v px during a 25 px drag", id, dy)
		}
	}
	time.Sleep(120 * time.Millisecond)
	h.pointer(scene.InputEventRelease, 215)
	if h.hidden("panel") {
		t.Fatal("a short slow drag must not close the sheet")
	}
	for id, y := range start {
		if got := h.top(id); got != y {
			t.Errorf("%s Y after release = %v, want %v", id, got, y)
		}
	}
}

// TestDragFastFlickCloses: a quick downward flick closes it even though the
// distance is small.
func TestDragFastFlickCloses(t *testing.T) {
	h := newDragHarness(t)
	// Deliver a flick within one frame, independent of renderer speed.
	h.queuePointer(scene.InputEventPress, 190)
	h.queuePointer(scene.InputEventMove, 200)
	h.queuePointer(scene.InputEventMove, 230)
	h.queuePointer(scene.InputEventRelease, 230)
	h.pump()
	if !h.hidden("panel") {
		t.Fatal("a fast flick must close the sheet")
	}
}

// TestDragSlowFarCloses: a slow drag past the close ratio still closes.
func TestDragSlowFarCloses(t *testing.T) {
	h := newDragHarness(t)
	h.pointer(scene.InputEventPress, 190)
	for _, y := range []float32{250, 350, 450, 560} {
		h.pointer(scene.InputEventMove, y)
		time.Sleep(200 * time.Millisecond)
	}
	h.pointer(scene.InputEventRelease, 560)
	if !h.hidden("panel") {
		t.Fatal("a long drag must close the sheet")
	}
}

// TestDragUpwardDoesNotMove: upward travel must never push the sheet up.
func TestDragUpwardDoesNotMove(t *testing.T) {
	h := newDragHarness(t)
	y := h.top("drawer-grab")
	h.pointer(scene.InputEventPress, 300)
	h.pointer(scene.InputEventMove, 200)
	if got := h.top("drawer-grab"); got != y {
		t.Fatalf("upward drag moved the grab bar from %v to %v", y, got)
	}
	h.pointer(scene.InputEventMove, 700)
	h.pointer(scene.InputEventCancel, 700)
	if h.hidden("panel") {
		t.Fatal("cancel must not close the sheet")
	}
	if got := h.top("drawer-grab"); got != y {
		t.Fatalf("cancel left the grab bar at %v, want %v", got, y)
	}
}

// TestPressOnOtherControlDoesNotDrag: a press on a different element inside the
// sheet must not start a drag.
func TestPressOnOtherControlDoesNotDrag(t *testing.T) {
	h := newDragHarness(t)
	y := h.top("drawer-grab")
	entity, ok := htmlui.ControlByID(h.world, h.page, "open-providers")
	if !ok {
		t.Fatal("no control entity for open-providers")
	}
	if err := h.runtime.HandleInput(scene.InputEvent{Kind: scene.InputEventPress, X: 210, Y: 600, Entity: entity}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	if err := h.runtime.HandleInput(scene.InputEvent{Kind: scene.InputEventMove, X: 210, Y: 700, Entity: entity}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	if got := h.top("drawer-grab"); got != y {
		t.Fatalf("press on another control moved the sheet from %v to %v", y, got)
	}
	if err := h.runtime.HandleInput(scene.InputEvent{Kind: scene.InputEventRelease, X: 210, Y: 700, Entity: entity}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	if h.hidden("panel") {
		t.Fatal("press on another control must not close the sheet")
	}
}
