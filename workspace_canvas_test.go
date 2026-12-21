package main

import (
	"image"
	"image/png"
	"math"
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

func TestWorkspaceImageCanvas(t *testing.T) {
	dir := workspaceTestDir(t)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "chart.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 900, 900))); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	h := newDragHarness(t)
	ui.RegisterRuntimeFeature[ui.AllWidgets](h.world)
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](h.world)
	clock := scene.NewTime()
	h.world.InsertResource(clock)
	h.click("back-history")
	h.click("open-workspace")
	state, frame := h.touchFrames()
	open := func() {
		h.click("ws-entry-0")
		for deadline := time.Now().Add(3 * time.Second); h.hidden("ws-preview") && time.Now().Before(deadline); {
			frame()
			time.Sleep(time.Millisecond)
		}
		// Advance the drawer entrance before sending clicks at layout coordinates.
		clock.Set(time.Second, clock.Elapsed+time.Second, clock.Frame+1)
		frame()
		frame()
		if h.hidden("ws-preview") || h.hidden("ws-canvas") || h.hidden("ws-zoom") {
			t.Fatal("missing image canvas")
		}
	}
	node := func(id string) htmlui.Node {
		n, ok := htmlui.NodeByID(h.world, h.page, id)
		if !ok {
			t.Fatal(id)
		}
		return n
	}
	rect := func(id string) htmlui.Rect {
		t.Helper()
		r, ok := node(id).Bounds()
		if !ok || r.Width <= 0 || r.Height <= 0 {
			t.Fatal(id, r)
		}
		return r
	}
	zoom := func(want string) {
		t.Helper()
		got, _ := node("ws-zoom-fit").Serialize()
		if !strings.Contains(got, want+"%") {
			t.Fatal(want, got)
		}
	}
	open()
	canvas := rect("ws-canvas")
	if canvas.Width < 300 || canvas.Height < 300 || canvas.Y+canvas.Height > rect("ws-zoom-in").Y {
		t.Fatal(canvas)
	}
	x, y := float64(canvas.X+canvas.Width/2), float64(canvas.Y+canvas.Height/2)
	tap := func(x, y float64) {
		state.TouchStart(x, y)
		frame()
		state.TouchEnd(x, y)
		frame()
	}
	tap(x, y)
	tap(x, y)
	zoom("250")
	before := rect("ws-image")
	if before.Width < canvas.Width*2.4 || before.Y >= canvas.Y {
		t.Fatal("image did not enlarge", before, canvas)
	}
	state.TouchStart(x, y)
	frame()
	state.TouchMove(x-45, y+28)
	frame()
	state.TouchEnd(x-45, y+28)
	frame()
	after := rect("ws-image")
	if math.Abs(float64(after.X-before.X+45)) > 1 || math.Abs(float64(after.Y-before.Y-28)) > 1 || canvas != rect("ws-canvas") {
		t.Fatal("incorrect pan", canvas, before, after, rect("ws-canvas"))
	}
	button := rect("ws-zoom-fit")
	tap(float64(button.X+20), float64(button.Y+20))
	zoom("100")
	state.MoveMouse(x, y)
	state.ScrollMouse(0, 1)
	frame()
	zoom("120")
	h.click("ws-zoom-in")
	zoom("180")
	mouseStart := rect("ws-image")
	state.PressMouse(input.MouseLeft, x, y)
	frame()
	state.MoveMouse(x+35, y-25)
	frame()
	state.ReleaseMouse(input.MouseLeft, x+35, y-25)
	frame()
	if r := rect("ws-image"); math.Abs(float64(r.X-mouseStart.X-35)) > 1 || math.Abs(float64(r.Y-mouseStart.Y+25)) > 1 {
		t.Fatal("mouse drag failed", mouseStart, r)
	}
	h.click("ws-zoom-out")
	zoom("120")
	h.click("ws-options")
	state.ScrollMouse(0, 1)
	frame()
	zoom("120")
	h.click("ws-back")
	h.click("ws-back")
	open()
	zoom("100")
	if _, ok := node("ws-image").Attribute("style"); ok {
		t.Fatal("stale zoom")
	}
}
