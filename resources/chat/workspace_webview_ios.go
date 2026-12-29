//go:build ios

package chat

/*
#include <stdint.h>
#include <stdlib.h>
*/
import "C"

import (
	"unsafe"

	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/window"
)

// Onix has no built-in iOS backend. The Metal view polls this single preview
// on the same main thread that runs OnixUpdate. Only new pages cross as text.
type iosPreviewBackend struct {
	current  *iosPreview
	revision uint64
}

type iosPreview struct {
	scene.WebViewOptions
	event func(scene.WebViewEvent)
}

var iosBrowser iosPreviewBackend

func init() {
	window.RegisterWebViewBackend(func(*window.Context) (scene.WebViewBackend, error) {
		return &iosBrowser, nil
	})
}

func (b *iosPreviewBackend) Create(opts scene.WebViewOptions, _ scene.WebViewInvoke, event func(scene.WebViewEvent)) (scene.WebViewHandle, error) {
	if opts.URL != "" || opts.HTML == "" || b.current != nil {
		return nil, scene.ErrWebViewUnavailable
	}
	b.revision++
	b.current = &iosPreview{opts, event}
	return b.current, nil
}

func (p *iosPreview) Navigate(string) error { return scene.ErrWebViewUnavailable }
func (p *iosPreview) Eval(string) error     { return scene.ErrWebViewUnavailable }
func (p *iosPreview) SetHTML(text string) error {
	p.HTML = text
	iosBrowser.revision++
	return nil
}
func (p *iosPreview) SetBounds(box scene.WebViewBounds) error {
	p.Bounds = box
	return nil
}
func (p *iosPreview) SetVisible(visible bool) error {
	p.Visible = visible
	return nil
}
func (p *iosPreview) Destroy() error {
	if iosBrowser.current == p {
		iosBrowser.current = nil
	}
	return nil
}

//export OnixHostWebLoaded
func OnixHostWebLoaded(revision C.uint64_t, success C.int) {
	p := iosBrowser.current
	if p == nil || p.event == nil || uint64(revision) != iosBrowser.revision {
		return
	}
	kind := scene.WebViewEventReady
	if success == 0 {
		kind = scene.WebViewEventError
	}
	p.event(scene.WebViewEvent{Kind: kind})
}

//export OnixHostWebPreview
func OnixHostWebPreview(revision *C.uint64_t, frame *C.float) *C.char {
	p := iosBrowser.current
	if p == nil {
		*revision = 0
		return nil
	}
	rect := unsafe.Slice(frame, 5)
	rect[0], rect[1] = C.float(p.Bounds.X), C.float(p.Bounds.Y)
	rect[2], rect[3] = C.float(p.Bounds.Width), C.float(p.Bounds.Height)
	rect[4] = 0
	if p.Visible {
		rect[4] = 1
	}
	if uint64(*revision) == iosBrowser.revision {
		return nil
	}
	*revision = C.uint64_t(iosBrowser.revision)
	return C.CString(p.HTML)
}
