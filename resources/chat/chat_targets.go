package chat

import (
	"net/url"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/diiyw/oneach/resources/chat/host"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

const (
	webLinkPrefix      = "web-link-"
	imagePreviewPrefix = "preview-image-"
)

func (m *Mod) markLink(node module.HTMLNode, prefix string) {
	m.linkID++
	node.SetAttribute("id", prefix+strconv.FormatUint(m.linkID, 10))
	node.SetAttribute("role", "link")
	node.SetAttribute("tabindex", "0")
}

// Onix taps can hit the focusable element itself or one of its visuals.
// Wrapped text fragments and image textures point back to their focus owner.
func (m *Mod) activateChatTarget(event module.Input) bool {
	c := m.context.Content()
	var target htmlui.Focusable
	switch event.Event.Kind {
	case scene.InputEventTap:
		if owner, ok := m.context.Get[htmlui.FocusOwner](event.Target); ok {
			target, _ = c.Get[htmlui.Focusable](owner.Entity)
		} else {
			target, _ = m.context.Get[htmlui.Focusable](event.Target)
		}
	case scene.InputEventKeyDown:
		if event.Event.Key != input.KeyEnter {
			return false
		}
		target, _ = c.Get[htmlui.Focusable](c.FocusedControl())
	default:
		return false
	}
	return m.openChatTarget(target.ID)
}

func (m *Mod) openChatTarget(id string) bool {
	if !strings.HasPrefix(id, workspaceLinkPrefix) && !strings.HasPrefix(id, webLinkPrefix) && !strings.HasPrefix(id, imagePreviewPrefix) {
		return false
	}
	if m.loadingDir || m.drawerPage != drawerClosed || m.picker != pickerClosed || m.attachOpen || m.selection != nil {
		return true
	}
	c := m.context.Content()
	node, ok := c.HTMLNode(c.Root(), id)
	if !ok {
		return true
	}
	switch {
	case strings.HasPrefix(id, workspaceLinkPrefix):
		name, _ := node.Attribute("data-workspace-path")
		m.openWorkspaceLink(name)
	case strings.HasPrefix(id, webLinkPrefix):
		href, _ := node.Attribute("href")
		if u, err := url.Parse(href); err == nil && isWebURL(u) {
			m.openWebURL(href)
		}
	case strings.HasPrefix(id, imagePreviewPrefix):
		src, _ := node.Attribute("src")
		m.previewChatImage(src)
	}
	return true
}

func isWebURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

func (m *Mod) openWebURL(href string) {
	chat := m.active
	done := func(result host.Result) {
		if result.Err != nil && !chat.deleted {
			m.chatNotice(chat, m.tr("host.failed", result.Err))
		}
	}
	if mobileHost() {
		if m.hostPoll != 0 {
			m.chatNotice(chat, m.tr("about.hostBusy"))
			return
		}
		m.hostPoll = host.Issue(host.KindOpenWebURL, href)
		m.hostDone = done
		return
	}
	go func() {
		if err := openDesktopURL(href); err != nil {
			m.submit(workerResult{kind: "file", fileDone: func() { done(host.Result{Err: err}) }})
		}
	}()
}

func openDesktopURL(target string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Run()
	case "darwin":
		return exec.Command("open", target).Run()
	default:
		return exec.Command("xdg-open", target).Run()
	}
}
