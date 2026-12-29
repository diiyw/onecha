package chat

import (
	"encoding/base64"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/onix-engine/onix/html/markup"
	"github.com/onix-engine/onix/html/parse"
	"github.com/onix-engine/onix/scene/node"
)

// Keep the file in an opaque sandbox, separate from the host's WebView bridge.
// The frame inherits the outer CSP. Nothing is served from a file URL or a
// localhost server, even when the file came from an untrusted chat reply.
const previewFrame = `<!doctype html><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; frame-src about:; script-src 'unsafe-inline' data:; worker-src 'none'; connect-src 'none'; style-src 'unsafe-inline' data:; img-src data:; font-src data:; media-src data:; base-uri 'none'; form-action 'none'">
<style>html,body,iframe{margin:0;border:0;width:100%;height:100%;display:block}body{overflow:hidden;background:white}</style>
<iframe sandbox="allow-scripts" referrerpolicy="no-referrer" srcdoc="`

func workspaceHTML(root *os.Root, dir, source string) (string, error) {
	doc, err := parse.ParseTree(strings.TrimPrefix(source, "\ufeff"))
	if err != nil {
		return "", appError("workspace.htmlInvalid")
	}
	// Bound both the number of file operations and the expanded document.
	assets := htmlAssets{root: root, dir: dir, remaining: 4 << 20, requests: 64}
	doc.KeepChildren(assets.prepare)
	return previewFrame + html.EscapeString("<!doctype html>"+markup.HTML(doc)) + `"></iframe>`, nil
}

type htmlAssets struct {
	root                *os.Root
	dir                 string
	remaining, requests int
}

// Keep local content and fragment links. Discard navigation, resource hints
// and nested browsing contexts before handing the document to the WebView.
func (a *htmlAssets) prepare(n *node.Node) bool {
	if n.Type != node.ElementNode {
		return true
	}
	switch n.Data {
	case "base", "iframe", "frame", "object", "embed":
		return false
	case "script":
		// Keep inline handlers and scripts inside the opaque frame. Never
		// turn a missing external script's fallback text into inline code.
		if ref, ok := n.Attr("src"); ok {
			src := a.inline(ref, "script")
			if src == "" {
				return false
			}
			n.SetAttr("src", src)
		}
		n.RemoveAttr("href")
		n.RemoveAttr("xlink:href")
	case "img":
		n.RemoveAttr("srcset")
		if src := a.inline(n.AttrValue("src"), "image"); src != "" {
			n.SetAttr("src", src)
		} else {
			n.RemoveAttr("src")
		}
	case "source":
		n.RemoveAttr("srcset")
	case "link":
		if !strings.EqualFold(n.AttrValue("rel"), "stylesheet") {
			return false
		}
		href := a.inline(n.AttrValue("href"), "style")
		if href == "" {
			return false
		}
		n.SetAttr("href", href)
	case "a", "area":
		if !strings.HasPrefix(n.AttrValue("href"), "#") {
			n.RemoveAttr("href")
		}
		n.RemoveAttr("xlink:href")
		n.RemoveAttr("ping")
	case "meta":
		n.RemoveAttr("http-equiv")
	}
	n.KeepChildren(a.prepare)
	return true
}

func (a *htmlAssets) inline(ref, kind string) string {
	if strings.HasPrefix(ref, "data:") {
		return ref
	}
	if a.requests == 0 || a.remaining == 0 || ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" || strings.Contains(u.Path, "\\") {
		return ""
	}
	path, err := workspaceTarget(a.dir, filepath.Clean(filepath.FromSlash(u.Path)))
	ext := strings.ToLower(filepath.Ext(path))
	if err != nil || kind == "style" && ext != ".css" || kind == "script" && ext != ".js" && ext != ".mjs" {
		return ""
	}
	a.requests--
	info, err := a.root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(a.remaining) {
		return ""
	}
	f, err := a.root.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(a.remaining)+1))
	if err != nil || len(data) > a.remaining {
		return ""
	}
	a.remaining -= len(data)
	mime := http.DetectContentType(data)
	switch {
	case kind == "script":
		mime = "text/javascript"
	case kind == "style":
		mime = "text/css"
	case svgFile(path):
		mime = "image/svg+xml"
	case !strings.HasPrefix(mime, "image/"):
		return ""
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}
