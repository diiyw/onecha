package chat

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/diiyw/oneach/resources/chat/host"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/mgl32"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

const detailSide = 3072

type imageCanvas struct {
	box      htmlui.Rect
	fit, pan mgl32.Vec2
	zoom     float32
	gesture  imageGesture
}

type imageGesture struct {
	count                 int
	point, down, tapPoint mgl32.Vec2
	span                  float32
	tap                   bool
	start, lastTap        time.Time
}

func (w *workspaceView) imageVisible() bool {
	return w != nil && w.preview != nil && w.preview.pixels != nil && !w.raw && !w.busy && w.form == "" && w.menuTrigger == ""
}

func (m *Mod) stopImageGesture() {
	if m.workspace != nil {
		m.workspace.canvas.gesture = imageGesture{}
	}
	if mobileHost() {
		host.PollImageTouches(0, 0, 0, 0)
	}
}

func (m *Mod) resetImageCanvas() {
	m.stopImageGesture()
	m.workspace.canvas = imageCanvas{zoom: 1}
	m.node("ws-image").RemoveAttribute("style")
	m.node("ws-zoom-fit").SetText("100%")
}

func (c *imageCanvas) center() mgl32.Vec2 {
	return mgl32.Vec2{c.box.X + c.box.Width/2, c.box.Y + c.box.Height/2}
}

// Keep the same image point under a moving pinch midpoint or wheel cursor.
// Axes that still fit remain centered. Larger axes stop at the image edge.
func (c *imageCanvas) move(from, to mgl32.Vec2, zoom float32) {
	center := c.center()
	zoom = max(1, min(16, zoom))
	c.pan = to.Sub(center).Sub(from.Sub(center).Sub(c.pan).Mul(zoom / c.zoom))
	c.zoom = zoom
	for i, dimension := range [2]float32{c.box.Width, c.box.Height} {
		limit := max(0, (c.fit[i]*zoom-dimension)/2)
		c.pan[i] = max(-limit, min(limit, c.pan[i]))
	}
}

func (c *imageCanvas) touch(t host.ImageTouch, now time.Time) {
	g := &c.gesture
	p := mgl32.Vec2{t.X, t.Y}
	if t.Count < 0 || t.Count > 2 {
		*g = imageGesture{}
		return
	}
	if t.Count == 0 {
		if g.tap && now.Sub(g.start) < 300*time.Millisecond {
			if now.Sub(g.lastTap) < 320*time.Millisecond && g.tapPoint.Sub(g.point).Len() < 24 {
				z := float32(1)
				if c.zoom == 1 {
					z = 2.5
				}
				c.move(g.point, g.point, z)
				g.lastTap = time.Time{}
			} else {
				g.lastTap, g.tapPoint = now, g.point
			}
		}
		g.count, g.tap = 0, false
		return
	}
	span := float32(0)
	if t.Count == 2 {
		q := mgl32.Vec2{t.X2, t.Y2}
		span = p.Sub(q).Len()
		p = p.Add(q).Mul(.5)
	}
	if g.count != t.Count {
		// Adding or lifting a finger changes the focus without moving the image.
		g.tap = g.count == 0 && t.Count == 1
		g.down, g.start = p, now
	} else {
		scale := float32(1)
		if t.Count == 2 && g.span > 1 && span > 1 {
			scale = span / g.span
		}
		c.move(g.point, p, c.zoom*scale)
		if p.Sub(g.down).Len() > swipeSlop {
			g.tap = false
		}
	}
	if !g.tap {
		g.lastTap = time.Time{}
	}
	g.count, g.point, g.span = t.Count, p, span
}

func (m *Mod) measureCanvas() (*imageCanvas, bool) {
	w := m.workspace
	r, ok := m.node("ws-canvas").Bounds()
	if !ok || r.Width <= 0 || r.Height <= 0 {
		return nil, false
	}
	c := &w.canvas
	if c.box != r {
		size := w.preview.pixels.Bounds().Size()
		wh := mgl32.Vec2{float32(size.X), float32(size.Y)}
		c.fit = wh.Mul(min(r.Width/wh.X(), r.Height/wh.Y()))
		c.box = r
		c.gesture = imageGesture{}
		c.move(c.center(), c.center(), c.zoom)
		m.drawImageCanvas(c)
	}
	return c, true
}

func (m *Mod) updateImageCanvas() {
	c, ok := m.measureCanvas()
	if !ok || !mobileHost() {
		return
	}
	r := c.box
	samples := host.PollImageTouches(r.X, r.Y, r.Width, r.Height)
	if len(samples) > 0 {
		for _, s := range samples {
			c.touch(s, time.Now())
		}
		m.drawImageCanvas(c)
	}
}

func (m *Mod) drawImageCanvas(c *imageCanvas) {
	if c.zoom > 1 && m.workspace.preview.moreDetail {
		m.loadImageDetail()
	}
	image := m.node("ws-image")
	if c.zoom == 1 {
		image.RemoveAttribute("style")
	} else {
		size := c.fit.Mul(c.zoom)
		x := (c.box.Width-size.X())/2 + c.pan.X()
		y := (c.box.Height-size.Y())/2 + c.pan.Y()
		image.SetAttribute("style", fmt.Sprintf("left:%.2fpx;top:%.2fpx;width:%.2fpx;height:%.2fpx", x, y, size.X(), size.Y()))
	}
	m.node("ws-zoom-fit").SetText(fmt.Sprintf("%.0f%%", c.zoom*100))
}

func (m *Mod) showPreviewImage(p *workspacePreview, name string) {
	m.setWorkspacePixels(p.pixels)
	m.node("ws-image").SetAttribute("src", thumbPrefix+"workspace")
	m.node("ws-image").SetAttribute("alt", name)
}

func (m *Mod) setWorkspacePixels(pixels *image.RGBA) {
	texture := graphics.TextureFromOwnedImage(pixels, graphics.TextureOptions{Mipmap: true, Usage: graphics.ResourceUsageDefault})
	m.images.forget("workspace")
	m.images.previews["workspace"] = &thumbnail{texture: texture}
	m.refreshImageProvider()
}

// Upgrade once on demand, without retaining a full camera image or blocking
// gestures. Keep the original preview if the file changed or decoding fails.
func (m *Mod) loadImageDetail() {
	w := m.workspace
	p := w.preview
	p.moreDetail = false
	dir, path := w.root, filepath.Join(w.dir, p.info.Name())
	go func() {
		var pixels *image.RGBA
		if p.text != "" {
			pixels, _ = rasterizeWorkspaceSVG(p.text, detailSide, detailSide)
		} else {
			root, err := os.OpenRoot(dir)
			if err != nil {
				return
			}
			detail, err := readWorkspaceFileAtSize(root, path, detailSide)
			root.Close()
			if err != nil || !sameWorkspaceEntry(p.info, detail.info) {
				return
			}
			pixels = detail.pixels
		}
		if pixels != nil {
			m.submit(workerResult{kind: "file", fileDone: func() {
				if m.workspace == w && w.preview == p {
					p.pixels = pixels
					m.setWorkspacePixels(pixels)
				}
			}})
		}
	}()
}

func (m *Mod) zoomWorkspaceImage(action string) {
	if !m.workspace.imageVisible() {
		return
	}
	c, ok := m.measureCanvas()
	if !ok {
		return
	}
	zoom := float32(1)
	switch action {
	case "ws-zoom-in":
		zoom = c.zoom * 1.5
	case "ws-zoom-out":
		zoom = c.zoom / 1.5
	}
	c.gesture = imageGesture{}
	c.move(c.center(), c.center(), zoom)
	m.drawImageCanvas(c)
}

func (m *Mod) handleImageInput(e scene.InputEvent) bool {
	if !e.Kind.IsPointer() {
		return false
	}
	c, ok := m.measureCanvas()
	if !ok {
		return false
	}
	p := mgl32.Vec2{e.X, e.Y}
	now := time.Now()
	switch e.Kind {
	case scene.InputEventWheel:
		if !inside(c.box, p) || e.WheelY == 0 {
			return false
		}
		c.move(p, p, c.zoom*float32(math.Pow(1.2, float64(max(-4, min(4, e.WheelY))))))
	case scene.InputEventPress:
		if !inside(c.box, p) {
			return false
		}
		c.touch(host.ImageTouch{Count: 1, X: e.X, Y: e.Y}, now)
	case scene.InputEventMove, scene.InputEventRelease:
		if c.gesture.count == 0 {
			return false
		}
		c.touch(host.ImageTouch{Count: 1, X: e.X, Y: e.Y}, now)
		if e.Kind == scene.InputEventRelease {
			c.touch(host.ImageTouch{}, now)
		}
	case scene.InputEventCancel:
		c.gesture = imageGesture{}
		return false
	default:
		return false
	}
	m.drawImageCanvas(c)
	return true
}
