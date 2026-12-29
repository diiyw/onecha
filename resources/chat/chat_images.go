package chat

import (
	"bytes"
	"image"
	"strings"

	"github.com/onix-engine/onix/module"
)

func (m *Mod) renderChatImage(node module.HTMLNode, file attachment, contain bool) {
	id := strings.TrimPrefix(file.ThumbURL, thumbPrefix)
	m.images.request(id, file.Data, contain)
	node.SetHidden(false)
	node.SetAttribute("id", imagePreviewPrefix+id)
	node.SetAttribute("src", file.ThumbURL)
	node.SetAttribute("alt", file.Name)
	node.SetAttribute("role", "button")
	node.SetAttribute("tabindex", "0")
}

func (m *Mod) previewChatImage(src string) {
	if src == "" {
		return
	}
	for _, file := range m.active.pending {
		if file.Image && file.ThumbURL == src {
			m.openChatImage(file)
			return
		}
	}
	for _, msg := range m.active.Messages {
		for _, file := range msg.Files {
			if file.Image && file.ThumbURL == src {
				m.openChatImage(file)
				return
			}
		}
	}
}

// The thumbnail may be cropped. Decode the original attachment off the UI
// thread and let the user close the viewer even while decoding.
func (m *Mod) openChatImage(file attachment) {
	m.clearSelection()
	m.setDrawerPage(drawerWorkspace)
	w := &workspaceView{fromChat: true, attachment: &file}
	m.workspace = w
	m.renderWorkspace()
	m.workspaceStatus(m.tr("workspace.working"))
	go func() {
		p := &workspacePreview{}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(file.Data))
		if err != nil {
			err = appError("attachment.invalidImage")
		} else {
			err = p.decodeImage(bytes.NewReader(file.Data), cfg, detailSide)
		}
		m.submit(workerResult{kind: "file", fileDone: func() {
			if m.workspace != w {
				return
			}
			if err != nil {
				m.workspaceError(err)
				return
			}
			m.workspaceStatus("")
			w.preview = p
			m.showPreviewImage(p, file.Name)
			m.renderWorkspace()
		}})
	}()
}
