package chat

import (
	"crypto/rand"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/diiyw/oneach/resources/chat/host"
)

// applyResult applies one background outcome on the Onix thread.
func (m *Mod) applyResult(result workerResult) {
	switch result.kind {
	case "file":
		result.fileDone()
	case "thumbnail":
		if m.images.finish(result.thumbnail) {
			m.refreshImageProvider()
		}
	case "clipboard":
		result.clipboard(result.copied)
	case "update-check":
		m.finishUpdateCheck(result.update, result.err)
	case "update-open":
		m.finishUpdate(result.err)
	case "round-start":
		chat := result.chat
		entry := &chat.Messages[chat.answer]
		chat.roundStart = len(entry.Parts)
		entry.Parts = append(entry.Parts, messagePart{kind: partReasoning, thinking: true})
	case "retry-start":
		m.restartRound(result.chat)
	case "compaction":
		m.applyCompaction(result.chat, result.compaction)
	case "retry-confirmation":
		if result.retry.ctx.Err() != nil {
			return
		}
		chat := result.chat
		chat.retry = result.retry
		chat.Messages[chat.answer].finishReasoning()
		m.renderAnswer(chat)
		if chat == m.active {
			m.updateComposer()
		}
	case "delta":
		m.applyDelta(result)
	case "done":
		m.applyDone(result)
	case "tool-start":
		chat := result.chat
		entry := &chat.Messages[chat.answer]
		entry.finishReasoning()
		entry.Parts = append(entry.Parts, messagePart{
			kind: partTool,
			tool: result.activity,
		})
		m.renderAnswer(chat)
	case "tool-done":
		chat := result.chat
		m.updateToolActivity(chat, result.toolStatus, result.text)
		if chat.approval != nil {
			chat.approval = nil
			if chat == m.active {
				m.updateComposer()
			}
		}
	case "plugin-tools":
		m.applyPluginTools(result)
	case "plugin", "plugin-ready":
		m.applyPlugin(result)
	case "models":
		m.applyModelList(result)
	case "approval":
		if result.approval.ctx.Err() != nil {
			return
		}
		if m.settings.AllowAllTools {
			result.approval.reply <- true
			return
		}
		result.chat.approval = result.approval
		m.updateToolActivity(result.chat, toolWaiting, "")
		if result.chat == m.active {
			m.updateComposer()
		}
	}
}

func (m *Mod) applyCompaction(chat *conversation, status compactionStatus) {
	entry := &chat.Messages[chat.answer]
	if status == compactionRunning {
		entry.finishReasoning()
		entry.Parts = append(entry.Parts, messagePart{kind: partCompaction, text: string(status)})
	} else if part := entry.lastPart(); part != nil && part.kind == partCompaction {
		part.text = string(status)
		entry.Parts = append(entry.Parts, messagePart{kind: partReasoning, thinking: true})
	}
	m.renderAnswer(chat)
}

func (m *Mod) restartRound(chat *conversation) {
	entry := &chat.Messages[chat.answer]
	start := chat.roundStart
	kept := entry.Parts[:start]
	for _, part := range entry.Parts[start:] {
		if part.kind == partCompaction {
			kept = append(kept, part)
		}
	}
	clear(entry.Parts[len(kept):])
	chat.roundStart = len(kept)
	entry.Parts = append(kept, messagePart{kind: partReasoning, thinking: true})
	if chat == m.active && m.answerView != nil {
		v := m.answerView
		start = min(start, len(v.parts))
		for _, part := range v.parts[start:] {
			delete(m.compactionViews, part.row)
			part.row.Remove()
			if part.reasoning != nil {
				delete(m.reasoningViews, part.reasoning.id)
			}
		}
		clear(v.parts[start:])
		v.parts = v.parts[:start]
		// Drop groups created by the discarded attempt and reopen the last
		// retained group if its separating text was rolled back.
		for len(v.groups) > 1 && v.lastGroup().start >= start {
			group := v.lastGroup()
			group.row.Remove()
			delete(m.toolGroups, group.id)
			v.groups = v.groups[:len(v.groups)-1]
		}
		if group := v.lastGroup(); group != nil && group.closedAt >= start {
			group.closedAt = -1
		}
		m.renderAnswer(chat)
	}
}

// Calls execute serially within a turn, so status updates belong to the last call.
func (m *Mod) updateToolActivity(chat *conversation, status toolStatus, output string) {
	activity := &chat.Messages[chat.answer].lastPart().tool
	activity.Status = status
	activity.Output = output
	m.renderAnswer(chat)
}

func (m *Mod) applyDelta(result workerResult) {
	chat := result.chat
	entry := &chat.Messages[chat.answer]
	if result.reasoning != "" {
		part := entry.lastPart()
		if part == nil || part.kind != partReasoning || !part.thinking {
			entry.Parts = append(entry.Parts, messagePart{kind: partReasoning, thinking: true})
			part = entry.lastPart()
		}
		chat.appendDelta(part, result.reasoning)
	}
	if result.text != "" {
		entry.finishReasoning()
		part := entry.lastPart()
		if part == nil || part.kind != partText {
			entry.Parts = append(entry.Parts, messagePart{kind: partText})
			part = entry.lastPart()
		}
		chat.appendDelta(part, result.text)
	}
}

// Only the last part of a running answer can grow. Reset drops the backing
// array without overwriting strings still displayed or saved in earlier parts.
func (chat *conversation) appendDelta(part *messagePart, fragment string) {
	if part.text == "" {
		chat.delta.Reset()
	}
	chat.delta.WriteString(fragment)
	part.text = chat.delta.String()
}

func (entry *message) finishReasoning() {
	if part := entry.lastPart(); part != nil && part.kind == partReasoning {
		part.thinking = false
	}
}

func (m *Mod) renderAnswer(chat *conversation) {
	if chat != m.active || m.answerView == nil {
		return
	}
	m.renderMessageParts(m.answerView, chat.Messages[chat.answer].Parts, chat.cancel != nil)
}

func (m *Mod) chatNotice(chat *conversation, text string) {
	msg := message{Role: "system", Text: text}
	chat.Messages = append(chat.Messages, msg)
	if chat == m.active {
		m.appendMessage(msg, len(chat.Messages)-1, false)
	}
}

func (m *Mod) applyDone(result workerResult) {
	chat := result.chat
	chat.delta.Reset()
	if result.summary.Text != "" {
		chat.summary = result.summary
	}
	chat.cancel()
	chat.cancel = nil
	chat.approval = nil
	chat.retry = nil
	entry := &chat.Messages[chat.answer]
	entry.toolSummary = result.toolSummary
	entry.finishReasoning()
	if entry.ImageMode {
		for _, file := range result.generated {
			entry.Files = append(entry.Files, file.attachment)
			if chat == m.active {
				m.images.setPreview(strings.TrimPrefix(file.ThumbURL, thumbPrefix), file.preview)
			}
		}
		if result.text != "" {
			entry.Parts = append(entry.Parts, messagePart{kind: partText, text: result.text})
		}
		if chat == m.active && m.answerView != nil {
			m.renderGeneratedImages(m.answerView, *entry, false)
		}
	}
	if result.stopped && entry.plainText() == "" {
		entry.Parts = append(entry.Parts, messagePart{kind: partText, text: m.tr("chat.stopped")})
	}
	m.renderAnswer(chat)
	if result.err != nil {
		m.chatNotice(chat, m.tr("chat.failed", result.err))
	}
	if chat == m.active {
		m.answerView = nil
		m.updateComposer()
	}
	m.saveChat(chat)
	if m.drawerPage == drawerHistory {
		if preview, ok := m.document.FindByID("history-preview-" + chat.id); ok {
			preview.SetText(chat.historyPreview(m.settings.Language))
		}
	}
}

// applyHostResult handles one native bridge reply.
func (m *Mod) applyHostResult(result host.Result) {
	if result.Err != nil {
		m.node("settings-status").SetText(m.tr("host.failed", result.Err))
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
	chat := m.pickChat
	if chat == nil {
		chat = m.active
	}
	m.addAttachmentTo(chat, name, data)
}

func (m *Mod) addAttachmentTo(chat *conversation, name string, data []byte) {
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
			m.active.pending = slices.Delete(m.active.pending, i, i+1)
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
