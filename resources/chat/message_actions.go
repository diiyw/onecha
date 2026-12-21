package chat

import (
	"encoding/base64"
	"strconv"
	"strings"

	"github.com/diiyw/oneach/resources/chat/host"
	"github.com/onix-engine/onix/module"
)

type userMessageView struct {
	index                  int
	row, text, actions     module.HTMLNode
	copy, edit, copyStatus module.HTMLNode
	copyStatusKey          string
}

type messageEditor struct {
	source                           *userMessageView
	row, input, cancel, send, status module.HTMLNode
	value, errorKey                  string
}

func (m *Mod) appendMessageActions(row, text module.HTMLNode, index int, msg message) {
	actions := m.template("tpl-message-actions").Clone()
	actions.RemoveAttribute("id")
	view := &userMessageView{
		index: index, row: row, text: text, actions: actions,
		copy: m.child(actions, "tpl-message-copy"), edit: m.child(actions, "tpl-message-edit"),
		copyStatus: m.child(actions, "tpl-message-copy-status"),
	}
	suffix := strconv.Itoa(index)
	view.copy.SetAttribute("id", "message-copy-"+suffix)
	view.edit.SetAttribute("id", "message-edit-"+suffix)
	view.copyStatus.RemoveAttribute("id")
	view.copy.SetHidden(strings.TrimSpace(msg.plainText()) == "")
	row.Append(actions)
	actions.SetHidden(false)
	m.userMessageViews[index] = view
	m.renderMessageActions(view)
}

func (m *Mod) renderMessageActions(view *userMessageView) {
	for _, button := range []struct {
		node module.HTMLNode
		key  string
	}{{view.copy, "message.copy"}, {view.edit, "message.edit"}} {
		label := m.tr(button.key)
		button.node.SetAttribute("aria-label", label)
		button.node.SetAttribute("title", label)
	}
	view.copyStatus.SetHidden(view.copyStatusKey == "")
	view.copyStatus.SetText(m.tr(view.copyStatusKey))
}

func (m *Mod) handleMessageClick(id string) bool {
	if strings.HasPrefix(id, "generated-") {
		m.handleGeneratedImage(id)
		return true
	}
	switch id {
	case "message-edit-cancel":
		if edit := m.messageEditor; edit != nil {
			m.closeMessageEditor()
			m.focusMessageControl("message-edit-" + strconv.Itoa(edit.source.index))
		}
		return true
	case "message-edit-send":
		if edit := m.messageEditor; edit != nil {
			msg := m.active.Messages[edit.source.index]
			value := strings.TrimSpace(edit.value)
			if value != "" || len(msg.Files) > 0 {
				m.sendUserMessage(message{Role: "user", Text: value, Files: msg.Files}, edit)
			}
		}
		return true
	}
	for _, prefix := range []string{"message-copy-", "message-edit-"} {
		suffix, ok := strings.CutPrefix(id, prefix)
		if !ok {
			continue
		}
		index, err := strconv.Atoi(suffix)
		view := m.userMessageViews[index]
		if err == nil && view != nil {
			if prefix == "message-copy-" {
				m.copyMessage(view)
			} else {
				m.openMessageEditor(view)
			}
			return true
		}
	}
	return false
}

func (m *Mod) openMessageEditor(source *userMessageView) {
	if m.messageEditor != nil && m.messageEditor.source == source {
		return
	}
	m.closeMessageEditor()
	row := m.template("tpl-message-editor").Clone()
	row.RemoveAttribute("id")
	edit := &messageEditor{
		source: source, row: row, value: m.active.Messages[source.index].plainText(),
		input: m.child(row, "tpl-message-edit-input"), cancel: m.child(row, "tpl-message-edit-cancel"),
		send: m.child(row, "tpl-message-edit-send"), status: m.child(row, "tpl-message-edit-status"),
	}
	edit.input.SetAttribute("id", "message-edit-input")
	edit.input.SetText(edit.value)
	edit.cancel.SetAttribute("id", "message-edit-cancel")
	edit.send.SetAttribute("id", "message-edit-send")
	edit.status.RemoveAttribute("id")
	source.row.Append(row)
	source.text.SetHidden(true)
	source.actions.SetHidden(true)
	row.SetHidden(false)
	m.messageEditor = edit
	m.renderMessageEditor(edit)
	m.focusMessageControl("message-edit-input")
}

func (m *Mod) renderMessageEditor(edit *messageEditor) {
	edit.input.SetAttribute("aria-label", m.tr("message.edit"))
	edit.cancel.SetText(m.tr("cancel"))
	edit.send.SetText(m.tr("composer.send"))
	edit.status.SetText(m.tr(edit.errorKey))
	edit.status.SetHidden(edit.errorKey == "")
	if strings.TrimSpace(edit.value) == "" && len(m.active.Messages[edit.source.index].Files) == 0 {
		edit.send.SetAttribute("disabled", "")
	} else {
		edit.send.RemoveAttribute("disabled")
	}
}

func (m *Mod) focusMessageControl(id string) {
	content := m.context.Content()
	if err := content.SyncHTML(); err == nil {
		if control, ok := content.HTMLControl(content.Root(), id); ok {
			content.Focus(control)
		}
	}
}

func (m *Mod) closeMessageEditor() {
	if edit := m.messageEditor; edit != nil {
		edit.row.Remove()
		edit.source.text.SetHidden(false)
		edit.source.actions.SetHidden(false)
		m.messageEditor = nil
	}
}

func (m *Mod) copyMessage(view *userMessageView) {
	value := m.active.Messages[view.index].plainText()
	if strings.TrimSpace(value) == "" {
		return
	}
	m.copyText(value, func(ok bool) { m.finishMessageCopy(view, ok) })
}

func (m *Mod) copyText(value string, done func(bool)) {
	if host.Available() {
		if m.hostPoll != 0 {
			done(false)
			return
		}
		// Carry exact UTF-8 across the native bridge's C string interface.
		m.hostPoll = host.Issue(host.KindCopyText, base64.StdEncoding.EncodeToString([]byte(value)))
		m.clipboardDone = done
		return
	}
	if h := m.context.Host(); h != nil && h.SetClipboardText != nil {
		h.SetClipboardText(value, func(ok bool) {
			go m.submit(workerResult{kind: "clipboard", clipboard: done, copied: ok})
		})
		return
	}
	done(false)
}

func (m *Mod) finishMessageCopy(view *userMessageView, copied bool) {
	if m.userMessageViews[view.index] != view {
		return
	}
	view.copyStatusKey = "message.copyFailed"
	if copied {
		view.copyStatusKey = "message.copied"
	}
	m.renderMessageActions(view)
}
