package chat

import (
	"runtime"
	"sync/atomic"
	"time"

	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/onix-engine/onix/window"
)

type workspaceWebView struct {
	handle     scene.WebViewHandle
	bounds     scene.WebViewBounds
	visible    bool
	fullscreen bool
	failed     atomic.Bool
	ready      atomic.Bool
	dismiss    atomic.Bool
	menu       bool
	deadline   time.Time
}

// The mobile hosts each embed a single preview above the Onix surface.
var webMenu [5]float32

func menuCutout(menu, page scene.WebViewBounds, radius float32) [5]float32 {
	return [5]float32{menu.X - page.X, menu.Y - page.Y, menu.Width, menu.Height, radius}
}

func (m *Mod) closeWorkspaceWebView() {
	if w := m.workspace; w != nil && w.web != nil {
		if mobileHost() {
			webMenu = [5]float32{}
		}
		_ = w.web.handle.Destroy()
		w.web = nil
	}
}

// The app uses a fixed-width viewport. Native browser controls use window
// points, except Android's FrameLayout which takes physical pixels.
func webViewBounds(box htmlui.Rect, ctx *window.Context) scene.WebViewBounds {
	sx, sy := float32(1), float32(1)
	if ctx != nil {
		width, height := ctx.GetViewport()
		ratio := float32(ctx.DevicePixelRatio())
		if runtime.GOOS == "android" {
			ratio = 1
		}
		sx = float32(ctx.Width) / float32(max(1, width)) / ratio
		sy = float32(ctx.Height) / float32(max(1, height)) / ratio
	}
	return scene.WebViewBounds{X: box.X * sx, Y: box.Y * sy, Width: box.Width * sx, Height: box.Height * sy}
}

func (m *Mod) syncWorkspaceWebView() {
	w := m.workspace
	if w == nil || w.preview == nil || w.preview.html == "" {
		return
	}
	if w.web != nil && w.web.dismiss.Swap(false) && w.menuTrigger != "" {
		m.closeWorkspaceMenu()
		return
	}
	if err := m.updateWorkspaceWebView(w); err != nil {
		m.closeWorkspaceWebView()
		w.preview.html = ""
		m.closeWorkspaceMenu()
		w.preview.renderErr = appError("workspace.webViewUnavailable")
		m.workspaceError(w.preview.renderErr)
		m.renderWorkspace()
	}
}

// Desktop Onix backends emit Ready when they create the control, before
// navigation completes. Only the trusted outer document reports window.load.
// The sandboxed file cannot access its parent or invoke workspace actions.
const previewDesktopEvents = `<script>
window.addEventListener("load", () => {
  document.documentElement.style.visibility = "visible";
  window.onix.invoke("preview-loaded", "");
}, {once:true});
document.addEventListener("click", () => {
  if (document.querySelector("iframe").inert) window.onix.invoke("preview-dismiss", "");
});
</script>`

func (m *Mod) newWorkspaceWebView(w *workspaceView, bounds scene.WebViewBounds) (*workspaceWebView, error) {
	if m.webBackend == nil {
		var ctx *window.Context
		if host := m.context.Host(); host != nil {
			ctx = host.Context
		}
		backend, err := window.NewWebViewBackend(ctx)
		if err != nil {
			return nil, err
		}
		m.webBackend = backend
	}
	view := &workspaceWebView{bounds: bounds, fullscreen: w.fullscreen, deadline: time.Now().Add(30 * time.Second)}
	options := scene.WebViewOptions{HTML: w.preview.html, Bounds: bounds, Visible: false}
	// GTK treats the initial window size as a minimum. Apply the real
	// viewport separately before revealing it so it can shrink on resize.
	if runtime.GOOS == "linux" {
		options.Bounds.Height = 1
		view.bounds = options.Bounds
	}
	wake := m.wake
	signal := func(flag *atomic.Bool) {
		if !flag.Swap(true) && wake != nil {
			wake()
		}
	}
	var invoke scene.WebViewInvoke
	if !mobileHost() && runtime.GOOS != "js" {
		options.HTML += previewDesktopEvents
		invoke = func(name, payload string) (string, error) {
			switch name {
			case "preview-loaded":
				signal(&view.ready)
			case "preview-dismiss":
				signal(&view.dismiss)
			default:
				return "", scene.ErrWebViewUnavailable
			}
			return "", nil
		}
	}
	handle, err := m.webBackend.Create(options, invoke, func(event scene.WebViewEvent) {
		switch event.Kind {
		case scene.WebViewEventReady:
			if invoke == nil {
				signal(&view.ready)
			}
		case scene.WebViewEventError, scene.WebViewEventClosed:
			signal(&view.failed)
		}
	})
	if err != nil {
		return nil, err
	}
	view.handle = handle
	return view, nil
}

func (m *Mod) updateWorkspaceWebView(w *workspaceView) error {
	active := !w.raw && w.form == "" && !m.dragging && m.closing == nil && !m.updates.promptOpen
	menu := w.menuTrigger != ""
	view := w.web
	if view != nil && (view.failed.Load() || !view.ready.Load() && time.Now().After(view.deadline)) {
		return scene.ErrWebViewUnavailable
	}
	if active && (view == nil || view.fullscreen != w.fullscreen || view.menu != menu || !view.visible && view.ready.Load()) {
		if err := m.context.Content().SyncHTML(); err != nil {
			return err
		}
	}
	box, ok := m.node("ws-html").Bounds()
	if !active || !ok || box.Width <= 0 || box.Height <= 0 {
		if view != nil && view.visible {
			view.visible = false
			return view.handle.SetVisible(false)
		}
		return nil
	}
	var ctx *window.Context
	if host := m.context.Host(); host != nil {
		ctx = host.Context
	}
	bounds := webViewBounds(box, ctx)
	if view == nil {
		var err error
		view, err = m.newWorkspaceWebView(w, bounds)
		if err != nil {
			return err
		}
		w.web = view
	}
	view.fullscreen = w.fullscreen
	if mobileHost() {
		webMenu = [5]float32{}
	}
	if menu {
		rect, ok := m.node("ws-menu").Bounds()
		if !ok {
			return nil
		}
		if mobileHost() {
			webMenu = menuCutout(webViewBounds(rect, ctx), bounds, 16*bounds.Width/box.Width)
		} else {
			// A desktop child window cannot be masked by Onix. Reserve room
			// underneath the compact action panel without unloading the page.
			top := max(box.Y, rect.Y+rect.Height+10)
			box.Height = max(1, box.Height-(top-box.Y))
			box.Y = top
			bounds = webViewBounds(box, ctx)
		}
	}
	if view.bounds != bounds {
		if err := view.handle.SetBounds(bounds); err != nil {
			return err
		}
		view.bounds = bounds
	}
	if !view.ready.Load() {
		return nil
	}
	if view.menu != menu {
		if !mobileHost() && runtime.GOOS != "js" {
			script := `document.querySelector("iframe").inert = false`
			if menu {
				script = `document.querySelector("iframe").inert = true`
			}
			if err := view.handle.Eval(script); err != nil {
				return err
			}
		}
		view.menu = menu
	}
	if !view.visible {
		if err := view.handle.SetVisible(true); err != nil {
			return err
		}
		view.visible = true
		m.node("ws-web-loading").SetHidden(true)
	}
	return nil
}
