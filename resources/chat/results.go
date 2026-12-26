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
	case "plugin-tools":
		m.applyPluginTools(result)
	case "plugin", "plugin-ready":
		m.applyPlugin(result)
	case "models":
		m.applyModelList(result)
	default:
		m.applyReply(result)
		if result.changesReplyStatus() {
			m.syncReplyStatus()
		}
		if result.kind != "delta" && result.kind != "round-start" {
			m.flushReplies()
		}
	}
}

// Only the visible answer needs a view update. Even a long stream or several
// retries while the display is off leave at most one redraw pending.
type replyChanges struct {
	answer, composer bool
	reset, notice    bool
	resetFrom        int
	finished         []*conversation
	generated        []generatedImage
	saveErr          error
}

// applyReply updates the conversation and its history file without touching
// Onix, textures or native controls. Exactly one consumer owns it at a time.
// It reports a successful, persisted completion for the notification host.
func (m *Mod) applyReply(result workerResult) bool {
	chat := result.chat
	if chat == nil || chat.deleted || result.completionID != chat.completionID || result.kind == "done" && chat.cancel == nil {
		return false
	}
	changes := &m.replyUI
	active := chat == m.active
	changes.answer = changes.answer || active
	switch result.kind {
	case "round-start":
		entry := &chat.Messages[chat.answer]
		chat.roundStart = len(entry.Parts)
		entry.Parts = append(entry.Parts, messagePart{kind: partReasoning, thinking: true})
	case "retry-start":
		if active && !changes.reset {
			changes.reset, changes.resetFrom = true, chat.roundStart
		}
		m.restartRound(chat)
	case "compaction":
		m.applyCompaction(chat, result.compaction)
	case "retry-confirmation":
		if result.retry.ctx.Err() == nil {
			changes.composer = changes.composer || active
			chat.retry = result.retry
			chat.Messages[chat.answer].finishReasoning()
		}
	case "delta":
		m.applyDelta(result)
	case "done":
		m.applyDone(result)
		err := m.store.saveChat(chat)
		if err != nil {
			changes.saveErr = err
		}
		changes.finished = append(changes.finished, chat)
		if active {
			changes.composer = true
			changes.notice = result.err != nil
			changes.generated = result.generated
		}
		return err == nil && result.err == nil && !result.stopped
	case "tool-start":
		entry := &chat.Messages[chat.answer]
		entry.finishReasoning()
		entry.Parts = append(entry.Parts, messagePart{kind: partTool, tool: result.activity})
	case "tool-done":
		chat.updateToolActivity(result.toolStatus, result.text)
		if chat.approval != nil {
			changes.composer = changes.composer || active
			chat.approval = nil
		}
	case "approval":
		if result.approval.ctx.Err() != nil {
			return false
		}
		if m.settings.AllowAllTools {
			result.approval.reply <- true
			return false
		}
		changes.composer = changes.composer || active
		chat.approval = result.approval
		chat.updateToolActivity(toolWaiting, "")
	}
	return false
}

// flushReplies runs on the Onix thread before accepting more input. Keep the
// existing message rows, editor and scroll position across a background run.
func (m *Mod) flushReplies() {
	changes := &m.replyUI
	if !changes.answer && len(changes.finished) == 0 {
		return
	}
	if changes.answer {
		chat := m.active
		m.scrollTranscript = m.scrollTranscript || m.transcriptAtBottom()
		if changes.reset && m.answerView != nil {
			m.trimAnswer(changes.resetFrom)
		}
		m.renderAnswer(chat)
		if chat.cancel == nil {
			entry := chat.Messages[chat.answer]
			if entry.ImageMode && m.answerView != nil {
				for _, file := range changes.generated {
					m.images.setPreview(strings.TrimPrefix(file.ThumbURL, thumbPrefix), file.preview)
				}
				m.renderGeneratedImages(m.answerView, entry, false)
			}
			if changes.notice {
				i := len(chat.Messages) - 1
				m.appendMessage(chat.Messages[i], i, false)
			}
			m.answerView = nil
		}
		if changes.composer {
			m.updateComposer()
		}
	}
	if changes.saveErr != nil {
		m.historyError(m.tr("history.saveFailed", changes.saveErr))
	}
	if m.drawerPage == drawerHistory {
		for _, chat := range changes.finished {
			if preview, ok := m.document.FindByID("history-preview-" + chat.id); ok {
				preview.SetText(chat.historyPreview(m.settings.Language))
			}
		}
	}
	*changes = replyChanges{}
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
}

func (m *Mod) trimAnswer(start int) {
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
}

// Calls execute serially within a turn, so status updates belong to the last call.
func (chat *conversation) updateToolActivity(status toolStatus, output string) {
	activity := &chat.Messages[chat.answer].lastPart().tool
	activity.Status = status
	activity.Output = output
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
		}
		if result.text != "" {
			entry.Parts = append(entry.Parts, messagePart{kind: partText, text: result.text})
		}
	}
	if result.stopped && entry.plainText() == "" {
		entry.Parts = append(entry.Parts, messagePart{kind: partText, text: m.tr("chat.stopped")})
	}
	if result.err != nil {
		chat.Messages = append(chat.Messages, message{Role: "system", Text: m.tr("chat.failed", result.err)})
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
