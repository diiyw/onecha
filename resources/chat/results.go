package chat

import (
	"crypto/rand"
	"encoding/json"
	"path/filepath"
	"strings"

	"onecha.local/app/resources/chat/host"
)

// applyResult applies one background outcome on the Onix thread.
func (m *Mod) applyResult(result workerResult) {
	if result.chat != nil && result.chat.deleted {
		return
	}
	switch result.kind {
	case "delta":
		m.applyDelta(result)
	case "done":
		m.applyDone(result)
	case "tool":
		m.chatNotice(result.chat, result.text)
	case "plugin-tools":
		m.applyPluginTools(result)
	case "plugin":
		m.applyPlugin(result)
	case "models":
		m.applyModelList(result)
	}
}

func (m *Mod) applyDelta(result workerResult) {
	chat := result.chat
	entry := &chat.Messages[chat.answer]
	entry.Text += result.text
	entry.Reasoning += result.reasoning
	if strings.TrimSpace(result.text) != "" {
		entry.Pending = false
	} else if strings.TrimSpace(result.reasoning) != "" {
		entry.Pending = true
	}
}

func (m *Mod) renderAnswer(chat *conversation) {
	if chat != m.active || m.answerView == nil {
		return
	}
	entry := &chat.Messages[chat.answer]
	m.renderMessageText(m.answerView, entry.Text)
	m.renderReasoning(m.answerView, entry.Reasoning, entry.Pending)
}

func (m *Mod) chatNotice(chat *conversation, text string) {
	msg := message{Role: "system", Text: text}
	chat.Messages = append(chat.Messages, msg)
	if chat == m.active {
		m.appendMessage(msg)
	}
}

func (m *Mod) applyDone(result workerResult) {
	chat := result.chat
	chat.cancel()
	chat.cancel = nil
	entry := &chat.Messages[chat.answer]
	entry.Pending = false
	if entry.Text == "" && result.text != "" {
		entry.Text = result.text
	}
	m.renderAnswer(chat)
	if result.err != nil {
		m.chatNotice(chat, "请求失败："+result.err.Error())
	}
	if chat == m.active {
		m.answerView = nil
		m.updateComposer()
	}
	m.saveChat(chat)
	if m.drawerPage == drawerHistory {
		if preview, ok := m.document.FindByID("history-preview-" + chat.id); ok {
			preview.SetText(chat.historyPreview())
		}
	}
}

// applyHostResult handles one native bridge reply.
func (m *Mod) applyHostResult(result host.Result) {
	if result.Err != nil {
		m.node("settings-status").SetText("原生操作失败：" + result.Err.Error())
		return
	}
	switch {
	case strings.Contains(result.Text, "\x00attachment"):
		m.addAttachment(result.Text, result.Data)
	default:
		if len(result.Data) > 0 {
			m.addAttachment(result.Text, result.Data)
		}
	}
}

// addAttachment stores one picked file and schedules its thumbnail.
func (m *Mod) addAttachment(name string, data []byte) {
	if len(data) == 0 {
		return
	}
	id := rand.Text()
	mime := "application/octet-stream"
	image := false
	if kind := strings.TrimSpace(m.mimeOf(name, data)); kind != "" {
		mime, image = kind, strings.HasPrefix(kind, "image/")
	}
	file := attachment{Name: name, MIME: mime, Data: data, Image: image}
	if image {
		file.ThumbURL = thumbPrefix + id
		m.images.request(id, data)
	}
	chat := m.pickChat
	if chat == nil {
		chat = m.active
	}
	chat.pending = append(chat.pending, file)
	if chat == m.active {
		m.renderAttachments()
		m.updateComposer()
	}
}

func (m *Mod) removeAttachment(url string) {
	id := strings.TrimPrefix(url, thumbPrefix)
	for i, file := range m.active.pending {
		if file.ThumbURL == url {
			m.active.pending = append(m.active.pending[:i], m.active.pending[i+1:]...)
			break
		}
	}
	m.images.forget(id)
	m.renderAttachments()
	m.updateComposer()
}

// mimeOf guesses a MIME type from the file name and magic bytes.
func (m *Mod) mimeOf(name string, data []byte) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".txt", ".md", ".json", ".csv", ".log", ".go", ".py", ".js", ".ts", ".html", ".css", ".xml", ".yaml", ".yml":
		return "text/plain"
	}
	switch {
	case len(data) > 8 && string(data[1:4]) == "PNG":
		return "image/png"
	case len(data) > 3 && data[0] == 0xFF && data[1] == 0xD8:
		return "image/jpeg"
	case len(data) > 3 && string(data[:3]) == "GIF":
		return "image/gif"
	case len(data) > 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	if json.Valid(data) {
		return "text/plain"
	}
	return ""
}
