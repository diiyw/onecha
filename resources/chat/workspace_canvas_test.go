package chat

import (
	"image"
	"image/color"
	"os"
	"testing"
	"time"

	"github.com/diiyw/oneach/resources/chat/host"
	"github.com/onix-engine/onix/mgl32"
	htmlui "github.com/onix-engine/onix/ui/html"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

func TestCanvasPinchAndPan(t *testing.T) {
	c := imageCanvas{box: htmlui.Rect{X: 10, Y: 20, Width: 300, Height: 300}, fit: mgl32.Vec2{300, 300}, zoom: 1}
	now := time.Now()
	touch := func(n int, x, y, x2, y2 float32) {
		now = now.Add(16 * time.Millisecond)
		c.touch(host.ImageTouch{Count: n, X: x, Y: y, X2: x2, Y2: y2}, now)
	}
	touch(1, 60, 130, 0, 0)
	touch(2, 60, 130, 160, 130)
	// Double the span and move the focal point from (110,130) to (130,140).
	touch(2, 230, 140, 30, 140)
	if c.zoom != 2 || c.pan != (mgl32.Vec2{70, 50}) {
		t.Fatal("pinch lost focus", c)
	}
	touch(1, 230, 140, 0, 0)
	if c.pan != (mgl32.Vec2{70, 50}) {
		t.Fatal("jump after lifting one finger", c)
	}
	touch(1, 210, 170, 0, 0)
	if c.pan != (mgl32.Vec2{50, 80}) {
		t.Fatal(c)
	}
	touch(1, -300, 500, 0, 0)
	if c.pan != (mgl32.Vec2{-150, 150}) {
		t.Fatal("edge clamp", c)
	}
	touch(2, 60, 170, 260, 170)
	touch(2, 150, 170, 170, 170)
	if c.pan != (mgl32.Vec2{}) || c.zoom != 1 {
		t.Fatal("pinch should reset to fit", c)
	}
	touch(-1, 0, 0, 0, 0)
	if c.gesture.count != 0 || c.gesture.tap {
		t.Fatal("cancelled gesture still active")
	}
	c.fit = mgl32.Vec2{300, 100}
	c.move(c.center(), mgl32.Vec2{999, 999}, 2)
	if c.pan != (mgl32.Vec2{150, 0}) {
		t.Fatal("small axis should remain centered", c)
	}
	c.move(c.center(), c.center(), 100)
	if c.zoom != 16 {
		t.Fatal("unbounded zoom")
	}
}

func TestWorkspaceBitmapFormats(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	src := image.NewRGBA(image.Rect(0, 0, 7, 5))
	src.Set(2, 3, color.RGBA{100, 120, 140, 255})
	for _, name := range []string{"a.bmp", "b.TIFF"} {
		f, err := root.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "a.bmp" {
			err = bmp.Encode(f, src)
		} else {
			err = tiff.Encode(f, src, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		p, err := readWorkspacePreview(root, name)
		if err != nil || p.pixels == nil || p.pixels.Bounds() != src.Bounds() || p.pixels.RGBAAt(2, 3) != src.RGBAAt(2, 3) {
			t.Fatal(name, err)
		}
	}
}
