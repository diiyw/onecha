package chat

import (
	"encoding/base64"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestWorkspaceHTMLFiles(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const source = "\ufeff<!doctype html><title>测试</title><p>one &amp; two</p>"
	for _, test := range []struct {
		name, text       string
		preview, invalid bool
	}{
		{"page.HTML", source, true, false},
		{"other.hTm", source, true, false},
		{"file.html.txt", source, false, false},
		{"empty.html", "", false, false},
		{"deep.html", strings.Repeat("<div>", 600), false, true},
	} {
		if err := root.WriteFile(test.name, []byte(test.text), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := readWorkspacePreview(root, test.name)
		if err != nil {
			t.Fatal(err)
		}
		if p.text != test.text || (p.html != "") != test.preview || (p.renderErr != nil) != test.invalid {
			t.Errorf("%s: preview length %d, render error %v", test.name, len(p.html), p.renderErr)
		}
	}
}

func TestWorkspaceHTMLAssets(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "workspace")
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const css = "p { color: green }"
	const svg = "<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>"
	if err := root.WriteFile("docs/main theme.css", []byte(css), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("logo.svg", []byte(svg), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "private.css")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.css")); err != nil {
		t.Log("symlinks unavailable", err)
	}
	doc, err := workspaceHTML(root, "docs", `<link rel="stylesheet" href="./main%20theme.css?v=2">
	<link rel="stylesheet" href="../../private.css"><link rel="stylesheet" href="../link.css">
	<link rel="preconnect" href="https://example.com"><meta http-equiv="refresh" content="0">
	<img src="../logo.svg"><img src="data:image/png;base64,abc"><img src="https://example.com">
	<a href="https://example.com">outside</a><a href="#here">here</a><p>A &amp; B</p>
	<script>alert(1)</script><iframe srcdoc="<b>nested</b>"></iframe>`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc, `<iframe sandbox="allow-scripts"`) || !strings.Contains(doc, "default-src 'none'") || strings.Contains(doc, "<p>") {
		t.Fatal("document must be isolated from the WebView host")
	}
	frame := html.UnescapeString(doc)
	for _, want := range []string{
		"data:text/css;base64," + base64.StdEncoding.EncodeToString([]byte(css)),
		"data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg)),
		"data:image/png;base64,abc", `href="#here"`, "<p>A &amp; B</p>",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, disallowed := range []string{"example.com", "nested", "refresh", base64.StdEncoding.EncodeToString([]byte("private"))} {
		if strings.Contains(frame, disallowed) {
			t.Errorf("unexpected %q", disallowed)
		}
	}
	assets := htmlAssets{root: root, dir: "docs", remaining: len(css) - 1, requests: 1}
	if assets.inline("main%20theme.css", "style") != "" || assets.requests != 0 {
		t.Fatal("asset limits ignored")
	}
}

func TestWorkspaceHTMLInteractions(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const js = "button.addEventListener('pointerdown', update)"
	if err := root.WriteFile("events.js", []byte(js), 0600); err != nil {
		t.Fatal(err)
	}
	const inline = `<script>if (1 < 2 && 2 > 1) document.addEventListener("touchstart", update)</script>`
	const source = `<button onclick="update()">Tap</button>` + inline + `<script src="./events.js?v=1" defer></script>
	<script src="https://example.org/bad.js"></script><script src="../../bad.js">fallback()</script>
	<script src="secrets.txt"></script>`
	doc, err := workspaceHTML(root, ".", source)
	if err != nil {
		t.Fatal(err)
	}
	frame := html.UnescapeString(doc)
	for _, want := range []string{inline, `onclick="update()"`, "data:text/javascript;base64," + base64.StdEncoding.EncodeToString([]byte(js)), "connect-src 'none'", "form-action 'none'", `sandbox="allow-scripts"`} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q in %s", want, frame)
		}
	}
	for _, forbidden := range []string{"allow-same-origin", "allow-top-navigation", "bad.js", "fallback()", "secrets.txt", "unsafe-eval"} {
		if strings.Contains(frame, forbidden) {
			t.Errorf("unexpected %s", forbidden)
		}
	}
}

type previewBrowser struct {
	scene.WebViewHandle
	options           scene.WebViewOptions
	event             func(scene.WebViewEvent)
	invoke            scene.WebViewInvoke
	inert             bool
	creates, destroys int
}

func (b *previewBrowser) Create(opts scene.WebViewOptions, invoke scene.WebViewInvoke, event func(scene.WebViewEvent)) (scene.WebViewHandle, error) {
	if invoke == nil || opts.URL != "" || opts.Visible || opts.HTML == "" {
		return nil, scene.ErrWebViewUnavailable
	}
	b.invoke = invoke
	b.creates++
	b.options, b.event = opts, event
	return b, nil
}

func (b *previewBrowser) Eval(script string) error {
	b.inert = strings.HasSuffix(script, "true")
	return nil
}

func (b *previewBrowser) SetVisible(visible bool) error {
	b.options.Visible = visible
	return nil
}

func (b *previewBrowser) SetBounds(bounds scene.WebViewBounds) error {
	b.options.Bounds = bounds
	return nil
}

func (b *previewBrowser) Destroy() error {
	b.destroys++
	return nil
}

func TestWebMenuCutout(t *testing.T) {
	page := scene.WebViewBounds{X: 40, Y: 568, Width: 760, Height: 1066}
	menu := scene.WebViewBounds{X: 380, Y: 494, Width: 432, Height: 508}
	if got := menuCutout(menu, page, 32); got != [5]float32{340, -74, 432, 508, 32} {
		t.Fatal("menu extends above and beyond the browser and must retain its rounded outline", got)
	}
}

func TestWorkspaceWebView(t *testing.T) {
	m, _ := newStreamingChat(t)
	content := m.context.Content()
	surface := content.Mut[htmlui.Surface](content.Root())
	surface.Width, surface.Height = 420, 900
	dir := t.TempDir()
	m.settings.FileRoots = []string{dir}
	const source = "<h1>工作空间</h1>"
	if err := os.WriteFile(filepath.Join(dir, "index.htm"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	b := &previewBrowser{}
	m.webBackend = b
	node := func(id string) htmlui.Node {
		t.Helper()
		n, ok := content.HTMLNode(content.Root(), id)
		if !ok {
			t.Fatal("missing", id)
		}
		return n
	}
	checkHidden := func(hidden bool, ids ...string) {
		t.Helper()
		for _, id := range ids {
			if _, got := node(id).Attribute("hidden"); got != hidden {
				t.Errorf("%s hidden = %t", id, got)
			}
		}
	}
	finish := func() {
		t.Helper()
		select {
		case result := <-m.results:
			m.applyResult(result)
		case <-time.After(3 * time.Second):
			t.Fatal("preview timed out")
		}
	}
	m.openWorkspace()
	m.onClick("ws-entry-0")
	finish()
	if b.creates != 1 || !strings.Contains(b.options.HTML, html.EscapeString(source)) || b.options.Bounds.Height <= 0 {
		t.Fatal("missing native preview")
	}
	checkHidden(false, "ws-html", "ws-toggle", "ws-edit", "ws-save-as")
	checkHidden(true, "ws-text", "ws-markdown", "ws-canvas", "ws-pdf", "ws-jpg")
	checkHidden(false, "ws-web-loading")
	b.event(scene.WebViewEvent{Kind: scene.WebViewEventReady})
	m.refreshWorkspace()
	if b.options.Visible {
		t.Fatal("showed a blank view on control creation")
	}
	m.onClick("ws-options")
	if _, err := b.invoke("preview-loaded", ""); err != nil {
		t.Fatal(err)
	}
	m.refreshWorkspace()
	checkHidden(true, "ws-web-loading")
	checkHidden(false, "ws-menu")
	if !b.options.Visible || !b.inert {
		t.Fatal("load finished under an open menu")
	}
	if _, err := b.invoke("preview-dismiss", ""); err != nil {
		t.Fatal(err)
	}
	m.refreshWorkspace()
	checkHidden(true, "ws-menu")
	if b.inert {
		t.Fatal("preview did not resume after outside click")
	}
	original := b.options.Bounds
	checkHidden(false, "ws-fullscreen")
	for _, exit := range []string{"ws-fullscreen", "ws-back"} {
		m.onClick("ws-fullscreen")
		checkHidden(true, "ws-footer", "ws-info", "ws-options")
		checkHidden(false, "ws-fullscreen", "ws-html")
		full := b.options.Bounds
		if !m.workspace.fullscreen || full.Width < 419 || full.Height < 840 || b.creates != 1 || !b.options.Visible {
			t.Fatalf("fullscreen was not expanded in place: old %+v full %+v", original, full)
		}
		m.onClick(exit)
		if m.workspace.fullscreen || b.options.Bounds != original || b.creates != 1 || b.destroys != 0 {
			t.Fatalf("did not restore original webview with %s: %+v", exit, b.options.Bounds)
		}
		checkHidden(false, "ws-footer", "ws-info", "ws-options")
	}
	surface = content.Mut[htmlui.Surface](content.Root())
	surface.Height = 720
	if err := content.SyncHTML(); err != nil {
		t.Fatal(err)
	}
	m.refreshWorkspace()
	if b.options.Bounds.Height >= original.Height {
		t.Fatal("WebView did not resize with the drawer")
	}
	m.onClick("ws-toggle")
	checkHidden(true, "ws-html", "ws-fullscreen")
	checkHidden(false, "ws-text")
	raw, _ := node("ws-text").Serialize()
	if b.options.Visible || !strings.Contains(raw, html.EscapeString(source)) {
		t.Fatal("source did not replace preview")
	}
	m.onClick("ws-toggle")
	m.onClick("ws-options")
	menuBox, _ := node("ws-menu").Bounds()
	if !b.options.Visible || !b.inert || b.options.Bounds.Y < menuBox.Y+menuBox.Height || b.creates != 1 {
		t.Fatal("menu should keep the same page visible below the actions", b.options.Bounds, menuBox)
	}
	m.onClick("ws-back")
	if !b.options.Visible || b.inert || b.creates != 1 {
		t.Fatal("closing menu reloaded the page")
	}
	for _, id := range []string{"ws-edit", "ws-save-as"} {
		m.onClick(id)
		if b.options.Visible {
			t.Fatal("preview covers", id)
		}
		if id == "ws-edit" && m.controlValue("ws-editor") != source {
			t.Fatal("editor did not preserve original source")
		}
		m.onClick("ws-back")
		if !b.options.Visible || b.creates != 1 {
			t.Fatal("preview was not restored after", id)
		}
	}
	m.onClick("ws-back")
	if b.destroys != 1 || m.workspace.web != nil {
		t.Fatal("leaked preview")
	}
	m.onClick("ws-back")
	m.openWorkspaceLink("index.htm")
	m.dragging = true
	finish()
	if b.creates != 1 {
		t.Fatal("preview created during drag")
	}
	m.dragging = false
	m.refreshWorkspace()
	if b.creates != 2 {
		t.Fatal("missing preview from chat after drag")
	}
	// A late callback from the previous page must not close its replacement.
	previous, stale := b.event, b.invoke
	m.openWorkspaceLink("index.htm")
	finish()
	previous(scene.WebViewEvent{Kind: scene.WebViewEventClosed})
	stale("preview-loaded", "")
	m.refreshWorkspace()
	if b.options.Visible {
		t.Fatal("stale load revealed the new page")
	}
	b.invoke("preview-loaded", "")
	m.refreshWorkspace()
	if b.destroys != 2 || b.creates != 3 || !b.options.Visible {
		t.Fatal("replacing the preview did not release only the previous page")
	}
	b.event(scene.WebViewEvent{Kind: scene.WebViewEventError})
	m.refreshWorkspace()
	checkHidden(true, "ws-html", "ws-toggle", "ws-web-loading")
	checkHidden(false, "ws-text", "ws-edit", "ws-status")
	if b.destroys != 3 || m.workspace.preview.text != source {
		t.Fatal("failed to restore source after WebView error")
	}
	m.onClick("ws-back")
	if m.workspace != nil || m.drawerPage != drawerClosed {
		t.Fatal("did not return to conversation")
	}
	m.openWorkspaceLink("index.htm")
	finish()
	m.workspace.web.deadline = time.Now().Add(-time.Second)
	m.refreshWorkspace()
	checkHidden(true, "ws-html", "ws-web-loading")
	checkHidden(false, "ws-text", "ws-status")
	if b.destroys != 4 {
		t.Fatal("loading timeout leaked a WebView")
	}
}
