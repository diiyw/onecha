package chat

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/onix-engine/onix/window"
)

func (m *Mod) pickReferenceImage() {
	if mobileHost() {
		m.pick(true)
		return
	}
	path, err := window.OpenFile(window.FileDialogOptions{
		Title:   m.tr("image.addReference"),
		Filters: []window.FileDialogFilter{{Name: m.tr("attachment.image"), Extensions: []string{"png", "jpg", "jpeg", "webp"}}},
	})
	if err != nil {
		m.appendSystem(m.tr("chat.failed", err))
		return
	}
	if path == "" {
		return
	}
	chat := m.active
	go func() {
		var data []byte
		f, err := os.Open(path)
		if err == nil {
			data, err = io.ReadAll(io.LimitReader(f, maxGeneratedBytes+1))
			f.Close()
		}
		m.submit(workerResult{kind: "file", fileDone: func() {
			if chat.deleted {
				return
			}
			switch {
			case err != nil:
				m.chatNotice(chat, m.tr("chat.failed", err))
			case len(data) > maxGeneratedBytes:
				m.chatNotice(chat, m.tr("image.tooLarge"))
			case len(data) == 0:
				m.chatNotice(chat, m.tr("image.invalidReference"))
			default:
				m.addAttachmentTo(chat, filepath.Base(path), data)
			}
		}})
	}()
}

func (m *Mod) renderGeneratedImages(v *view, msg message, live bool) {
	container := m.child(v.row, "msg-files")
	container.Clear()
	container.SetAttribute("class", "generated-images")
	container.SetHidden(!live && len(msg.Files) == 0)
	if live {
		progress := m.template("tpl-image-progress").Clone()
		progress.RemoveAttribute("id")
		progress.SetHidden(false)
		label := m.child(progress, "image-progress-label")
		label.SetAttribute("id", "generating-label")
		label.SetText(m.tr("image.generating"))
		container.Append(progress)
		return
	}
	for _, file := range msg.Files {
		id := strings.TrimPrefix(file.ThumbURL, thumbPrefix)
		m.images.request(id, file.Data, true)
		item := m.template("tpl-generated-image").Clone()
		item.RemoveAttribute("id")
		item.SetHidden(false)
		img := m.child(item, "generated-preview")
		img.RemoveAttribute("id")
		img.SetAttribute("src", file.ThumbURL)
		img.SetAttribute("alt", file.Name)
		for _, action := range []string{"save", "reference"} {
			button := m.child(item, "generated-"+action)
			button.SetAttribute("id", "generated-"+action+"-"+id)
			button.SetText(m.tr("image." + action))
		}
		container.Append(item)
	}
}

func (m *Mod) translateGeneratedImages() {
	if label, ok := m.document.FindByID("generating-label"); ok {
		label.SetText(m.tr("image.generating"))
	}
	for _, msg := range m.active.Messages {
		if msg.Role == "assistant" && msg.ImageMode {
			for _, file := range msg.Files {
				id := strings.TrimPrefix(file.ThumbURL, thumbPrefix)
				for _, action := range []string{"save", "reference"} {
					m.node("generated-" + action + "-" + id).SetText(m.tr("image." + action))
				}
			}
		}
	}
}

func (m *Mod) handleGeneratedImage(id string) {
	action, key, _ := strings.Cut(strings.TrimPrefix(id, "generated-"), "-")
	for _, msg := range m.active.Messages {
		if msg.Role != "assistant" || !msg.ImageMode {
			continue
		}
		for _, file := range msg.Files {
			if file.ThumbURL != thumbPrefix+key {
				continue
			}
			switch action {
			case "save":
				m.saveGeneratedImage(file)
			case "reference":
				channel := m.settings.activeProvider()
				if channel.imageMode() && !slices.Contains(lookupPickerModel(channel.Model).capabilities, "image") {
					m.appendSystem(m.tr("image.noReference"))
					return
				}
				// The composer owns its cropped thumbnail. Removing it must
				// not evict the full-frame preview in the transcript.
				m.addAttachmentTo(m.active, file.Name, file.Data)
			}
			return
		}
	}
}

func (m *Mod) saveGeneratedImage(file attachment) {
	if m.loadingDir {
		return
	}
	name, err := workspaceTarget(".", file.Name)
	if err != nil || filepath.Base(name) != name {
		m.appendSystem(m.tr("workspace.invalid"))
		return
	}
	m.setDrawerPage(drawerWorkspace)
	dir, err := m.workspaceDir()
	m.workspace = &workspaceView{root: dir, dir: ".", fromChat: true}
	m.renderWorkspace()
	m.node("ws-title").SetText(name)
	if err != nil {
		m.workspaceError(err)
		return
	}
	m.workspaceJob(func(root *os.Root) error {
		return createWorkspaceFile(root, name, func(w io.Writer) error {
			_, err := w.Write(file.Data)
			return err
		})
	}, func() { m.previewWorkspaceFile(name) })
}
