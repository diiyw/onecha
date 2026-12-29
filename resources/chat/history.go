package chat

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/diiyw/oneach/resources/chat/host"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

// Each conversation has its own file. Drafts, picked files and a running reply
// stay with their conversation while the user browses another one.
type conversation struct {
	project      string
	id           string
	Updated      time.Time
	Messages     []message
	deleted      bool
	draft        string
	pending      []attachment
	cancel       context.CancelFunc
	completionID uint64
	approval     *toolApproval
	retry        *retryConfirmation
	answer       int
	roundStart   int
	delta        strings.Builder
	summary      contextSummary
}

const chatHistoryVersion = 2

// Collapse whitespace only up to the visible title or preview. An answer may
// contain thousands of lines that will never appear in the history drawer.
func historyExcerpt(text string, limit int) string {
	var out strings.Builder
	space := false
	for _, r := range text {
		if unicode.IsSpace(r) {
			space = out.Len() > 0
			continue
		}
		if space && limit > 0 {
			out.WriteByte(' ')
			limit--
			space = false
		}
		if limit == 0 {
			out.WriteRune('…')
			break
		}
		out.WriteRune(r)
		limit--
	}
	return out.String()
}

// Each timeline part gets a JSONL record in display order and shares the ID
// of its parent message.
type chatRecord struct {
	Project      string         `json:"project,omitempty"`
	Resource     bool           `json:"resource,omitempty"`
	Type         string         `json:"type"`
	Version      int            `json:"version,omitempty"`
	ID           string         `json:"id,omitempty"`
	Updated      time.Time      `json:"updated,omitempty"`
	Draft        string         `json:"draft,omitempty"`
	PendingFiles []attachment   `json:"pendingFiles,omitempty"`
	Role         string         `json:"role,omitempty"`
	ImageMode    bool           `json:"imageMode,omitempty"`
	Text         string         `json:"text,omitempty"`
	Tool         *toolActivity  `json:"tool,omitempty"`
	Tools        []toolActivity `json:"tools,omitempty"` // Version 1.
	Files        []attachment   `json:"files,omitempty"`
	Error        string         `json:"error,omitempty"`
	Summary      contextSummary `json:"contextSummary,omitzero"`
	ToolSummary  contextSummary `json:"toolSummary,omitzero"`
}

func (c *conversation) title(language uiLanguage) string {
	for _, msg := range c.Messages {
		if msg.Role == "user" {
			if title := historyExcerpt(msg.Text, 40); title != "" {
				return title
			}
			if len(msg.Files) > 0 {
				return msg.Files[0].Name
			}
		}
	}
	return language.text("history.new")
}

func (s *store) historyDir() string {
	return filepath.Join(filepath.Dir(s.path), "history")
}

func (s *store) chatPath(id string) string {
	return filepath.Join(s.historyDir(), id+".jsonl")
}

func (s *store) loadHistory(chats []*conversation) ([]*conversation, error) {
	files, err := os.ReadDir(s.historyDir())
	if errors.Is(err, os.ErrNotExist) {
		return chats, nil
	}
	if err != nil {
		return chats, err
	}
	// New conversations can already be streaming when history is first opened.
	known := make(map[string]bool, len(chats))
	for _, chat := range chats {
		known[chat.id] = true
	}
	var readErr error
	for _, file := range files {
		if file.IsDir() || filepath.Ext(file.Name()) != ".jsonl" {
			continue
		}
		id := strings.TrimSuffix(file.Name(), ".jsonl")
		if known[id] {
			continue
		}
		c, err := s.loadChat(id, filepath.Join(s.historyDir(), file.Name()))
		if err != nil {
			readErr = err
			continue
		}
		chats = append(chats, c)
	}
	sort.SliceStable(chats, func(i, j int) bool { return chats[i].Updated.After(chats[j].Updated) })
	return chats, readErr
}

func (s *store) loadChat(id, path string) (*conversation, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	chat := &conversation{id: id}
	messageParts := make(map[string][]messagePart)
	messageIDs := make(map[string]int)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 64<<20)
	line := 0
	version := 0
	for scanner.Scan() {
		line++
		text := bytes.TrimSpace(scanner.Bytes())
		if len(text) == 0 {
			continue
		}
		var record chatRecord
		if err := json.Unmarshal(text, &record); err != nil {
			return nil, appError("error.historyParse", line, err)
		}
		switch record.Type {
		case "meta":
			if version != 0 || (record.Version != 1 && record.Version != chatHistoryVersion) {
				return nil, appError("error.historyVersion", line)
			}
			version = record.Version
			chat.project = record.Project
			chat.Updated = record.Updated
			chat.draft = record.Draft
			chat.pending = record.PendingFiles
			chat.summary = record.Summary
		case partReasoning, partText, partTool, partCompaction:
			if record.ID == "" {
				return nil, appError("error.historyID", line)
			}
			parts := messageParts[record.ID]
			if version == 1 && record.Type == partReasoning && len(parts) > 0 {
				// Version 1 treats repeated reasoning records as fragments of one thought.
				parts[len(parts)-1].text += record.Text
				continue
			}
			part := messagePart{kind: record.Type, text: record.Text}
			if record.Type == partTool {
				if record.Tool == nil {
					return nil, appError("error.historyTool", line)
				}
				part.tool = *record.Tool
			}
			messageParts[record.ID] = append(parts, part)
		case "message":
			if record.ID == "" || record.Role == "" {
				return nil, appError("error.historyFields", line)
			}
			if record.Role == "system" && len(chat.Messages) > 0 {
				previous := &chat.Messages[len(chat.Messages)-1]
				if previous.Role == "assistant" && !previous.Resource {
					if activity, ok := legacyToolNotice(record.Text); ok {
						// This notice followed the assistant's text in the transcript.
						if previous.Text != "" {
							previous.Parts = append(previous.Parts, messagePart{kind: partText, text: previous.Text})
							previous.Text = ""
						}
						previous.Parts = append(previous.Parts, messagePart{kind: partTool, tool: activity})
						continue
					}
				}
			}
			messageIDs[record.ID] = len(chat.Messages)
			msg := message{
				Resource: record.Resource, Role: record.Role, Text: record.Text, Files: record.Files,
				Error: record.Error, toolSummary: record.ToolSummary, ImageMode: record.ImageMode,
			}
			for _, activity := range record.Tools {
				msg.Parts = append(msg.Parts, messagePart{kind: partTool, tool: activity})
			}
			chat.Messages = append(chat.Messages, msg)
		default:
			return nil, appError("error.historyRecord", line, record.Type)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if version == 0 {
		return nil, appError("error.historyMetadata")
	}
	for id, index := range messageIDs {
		msg := &chat.Messages[index]
		msg.Parts = append(messageParts[id], msg.Parts...)
	}
	if chat.summary.Through <= 0 || chat.summary.Through > len(chat.Messages) || strings.TrimSpace(chat.summary.Text) == "" {
		chat.summary = contextSummary{}
	}
	return chat, nil
}

// Earlier versions stored tool results as system messages in the form name：output.
func legacyToolNotice(text string) (toolActivity, bool) {
	name, output, found := strings.Cut(text, "：")
	if !found || name == "" || strings.ContainsFunc(name, invalidToolNameRune) {
		return toolActivity{}, false
	}
	status := toolComplete
	switch {
	case strings.HasSuffix(output, "工具调用失败："+errToolDenied.Error()):
		status = toolDenied
	case strings.HasPrefix(output, "工具调用失败："), strings.Contains(output, "\n工具调用失败："), output == "未知工具："+name:
		status = toolFailed
	}
	return toolActivity{Name: name, Status: status, Output: output}, true
}

func (chat *conversation) writeRecords(encoder *json.Encoder) error {
	record := chatRecord{
		Type: "meta", Project: chat.project, Version: chatHistoryVersion, Updated: chat.Updated,
		Draft: chat.draft, PendingFiles: chat.pending, Summary: chat.summary,
	}
	if err := encoder.Encode(&record); err != nil {
		return err
	}
	for index, msg := range chat.Messages {
		id := strconv.Itoa(index)
		for i := range msg.Parts {
			part := &msg.Parts[i]
			if part.kind == partReasoning && strings.TrimSpace(part.text) == "" {
				continue
			}
			if part.kind == partCompaction && part.text == string(compactionRunning) {
				continue
			}
			record = chatRecord{Type: part.kind, ID: id, Text: part.text}
			if part.kind == partTool {
				record.Tool = &part.tool
			}
			if err := encoder.Encode(&record); err != nil {
				return err
			}
		}
		record = chatRecord{
			Type: "message", ID: id, Resource: msg.Resource, Role: msg.Role, Text: msg.Text,
			Files: msg.Files, Error: msg.Error, ToolSummary: msg.toolSummary, ImageMode: msg.ImageMode,
		}
		if err := encoder.Encode(&record); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) saveChat(chat *conversation) error {
	if chat.deleted {
		return nil
	}
	dir := s.historyDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".chat-*.jsonl")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writer := bufio.NewWriter(file)
	if err := chat.writeRecords(json.NewEncoder(writer)); err != nil {
		file.Close()
		return err
	}
	if err := writer.Flush(); err != nil {
		file.Close()
		return err
	}
	closeErr := file.Close()
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), s.chatPath(chat.id))
}

func (s *store) deleteChat(id string) error {
	err := os.Remove(s.chatPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (m *Mod) historyError(text string) {
	node := m.node("history-status")
	node.SetText(text)
	node.SetHidden(false)
}

func (m *Mod) saveChat(chat *conversation) {
	if err := m.store.saveChat(chat); err != nil {
		m.historyError(m.tr("history.saveFailed", err))
	}
}

func (m *Mod) recordTurn(chat *conversation) {
	if chat.id == "" {
		chat.id = rand.Text()
		m.blank = &conversation{project: chat.project}
	} else {
		for i, c := range m.chats {
			if chat == c {
				m.chats = slices.Delete(m.chats, i, i+1)
				break
			}
		}
	}
	chat.Updated = host.Now()
	m.chats = append([]*conversation{chat}, m.chats...)
	m.saveChat(chat)
}

func (m *Mod) clearHistoryRows() {
	for _, group := range []string{"today", "yesterday", "earlier", "sorted"} {
		m.node("history-" + group).SetHidden(true)
		m.node("history-" + group + "-list").Clear()
	}
}

func (m *Mod) refreshHistoryDate() {
	if m.drawerPage != drawerHistory {
		return
	}
	now := time.Now()
	if now.Before(m.historyNextCheck) {
		return
	}
	m.historyNextCheck = now.Add(time.Second)
	zone := host.SystemTimeZone()
	if zone != m.historyZone || calendarDay(zone.Local(now)) != m.historyDay {
		m.renderHistory()
	}
}

func (m *Mod) renderHistory() {
	if m.drawerPage != drawerHistory {
		return
	}
	if !m.historyLoaded && !m.loadingDir {
		var err error
		m.chats, err = m.store.loadHistory(m.chats)
		m.historyLoaded = true
		if err != nil {
			m.historyError(m.tr("history.readFailed", err))
		}
	}
	m.node("project-chat-count").SetText(strconv.Itoa(m.projectCount(m.settings.ActiveProject)))
	m.resetHistorySwipe()
	m.clearHistoryRows()
	m.historyZone = host.SystemTimeZone()
	m.historyDay = calendarDay(m.historyZone.Local(time.Now()))
	query := m.historyQuery
	found := false
	chats := m.chats
	m.node("project-order").SetText(m.tr("project.recent"))
	if m.projects.reversed {
		chats = slices.Clone(chats)
		slices.Reverse(chats)
		m.node("project-order").SetText(m.tr("project.oldest"))
	}
	for _, c := range chats {
		if c.project != m.settings.ActiveProject {
			continue
		}
		title := c.title(m.settings.Language)
		if query != "" && !strings.Contains(strings.ToLower(title), query) && !c.matchesHistory(query) {
			continue
		}
		found = true
		group, timestamp := historyDate(m.historyZone.Local(c.Updated), m.historyDay, m.settings.Language)
		row := m.template("tpl-history").Clone()
		row.SetAttribute("id", "history-row-"+c.id)
		open := m.child(row, "history-open")
		open.SetAttribute("id", "chat-"+c.id)
		open.SetAttribute("aria-label", m.tr("history.openNamed", title))
		templates := m.template("tpl-markdown")
		setMessageText(templates, m.child(row, "history-title"), title)
		preview := m.child(row, "history-preview")
		preview.SetAttribute("id", "history-preview-"+c.id)
		setMessageText(templates, preview, c.historyPreview(m.settings.Language))
		m.child(row, "history-time").SetText(timestamp)
		move := m.child(row, "history-move")
		move.SetAttribute("id", "project-move-"+c.id)
		move.SetAttribute("aria-label", m.tr("project.move"))
		move.SetHidden(!m.hasOtherProject())
		link := m.child(row, "history-link")
		link.SetAttribute("id", "project-link-"+c.id)
		label := m.child(row, "history-link-name")
		label.RemoveAttribute("id")
		file, _ := historyFile(c)
		if file != "" {
			label.SetText(filepath.Base(file))
			link.SetAttribute("aria-label", file)
		}
		link.SetHidden(file == "")
		if file != "" {
			row.SetAttribute("data-file", "true")
		}
		deleteID := "history-delete-" + c.id
		open.SetAttribute("aria-controls", deleteID)
		remove := m.child(row, "history-delete")
		remove.SetAttribute("id", deleteID)
		remove.SetText(m.tr("delete"))
		remove.SetAttribute("aria-label", m.tr("history.deleteNamed", title))
		if c == m.active {
			row.SetAttribute("class", "history-item current")
			open.SetAttribute("aria-current", "true")
		}
		row.SetHidden(false)
		if m.projects.reversed {
			group = "sorted"
		}
		m.node("history-" + group).SetHidden(false)
		m.node("history-" + group + "-list").Append(row)
	}
	empty := m.node("history-empty")
	empty.SetHidden(found)
	m.node("history-start").SetHidden(found || query != "")
	if query == "" {
		empty.SetText(m.tr("history.empty"))
	} else {
		empty.SetText(m.tr("history.noMatches"))
	}
}

// Use UTC only for arithmetic on the already-local year, month and day.
// A local midnight (or the same hour yesterday) may not exist during DST.
func calendarDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func historyDate(updated, today time.Time, language uiLanguage) (group, label string) {
	if updated.IsZero() {
		return "earlier", ""
	}
	switch calendarDay(updated) {
	case today:
		return "today", updated.Format("15:04")
	case today.AddDate(0, 0, -1):
		return "yesterday", language.text("history.yesterdayAt", updated.Format("15:04"))
	}
	if updated.Year() == today.Year() {
		return "earlier", updated.Format(language.text("history.date"))
	}
	return "earlier", updated.Format(language.text("history.dateWithYear"))
}

func (c *conversation) matchesHistory(query string) bool {
	for _, msg := range c.Messages {
		if msg.Role != "user" && msg.Role != "assistant" {
			continue
		}
		if strings.Contains(strings.ToLower(msg.plainText()), query) {
			return true
		}
		for _, file := range msg.Files {
			if strings.Contains(strings.ToLower(file.Name), query) {
				return true
			}
		}
	}
	return false
}

func (c *conversation) historyPreview(language uiLanguage) string {
	for i := len(c.Messages) - 1; i >= 0; i-- {
		msg := c.Messages[i]
		if msg.Role != "user" && msg.Role != "assistant" {
			continue
		}
		text := msg.plainText()
		if before, _, hasCode := strings.Cut(text, "```"); hasCode {
			text = strings.TrimSpace(before)
			if text == "" {
				return language.text("history.code")
			}
		}
		if preview := historyExcerpt(text, 120); preview != "" {
			return preview
		}
		if len(msg.Files) > 0 {
			return msg.Files[0].Name
		}
	}
	return ""
}

func (m *Mod) searchHistory(value string) {
	query := strings.ToLower(strings.TrimSpace(value))
	if query == m.historyQuery {
		return
	}
	m.historyQuery = query
	m.resetListScroll("history-scroll")
	m.renderHistory()
}

func (m *Mod) handleHistoryInput(event module.Input) bool {
	swipe := &m.historySwipe
	if event.Event.Kind == scene.InputEventWheel {
		m.resetHistorySwipe()
		return false
	}
	if event.Event.Kind == scene.InputEventKeyDown {
		switch event.Event.Key {
		case input.KeyEscape:
			if swipe.openID != "" || swipe.press.horizontal {
				m.resetHistorySwipe()
				return true
			}
		case input.KeyDelete:
			content := m.context.Content()
			if control := content.Ref[htmlui.Control](content.FocusedControl()); control != nil {
				if id, ok := strings.CutPrefix(control.ID, "chat-"); ok && id != "" {
					m.resetHistorySwipe()
					swipe.openID = id
					m.setHistorySwipeOffset(id, swipeActionWidth)
					return true
				}
			}
		}
	}
	id, ok := strings.CutPrefix(event.HTMLID, "chat-")
	if !ok {
		id, _ = strings.CutPrefix(event.HTMLID, "history-delete-")
	}
	wasHorizontal := swipe.press.horizontal
	swipe.handle(event, id, m.setHistorySwipeOffset)
	if wasHorizontal != swipe.press.horizontal {
		if scroll := m.listScroll("history-scroll"); scroll != nil {
			// The scroll container otherwise cancels touch capture once it
			// sees vertical travel, even when the gesture is mostly sideways.
			scroll.DisableDrag = swipe.press.horizontal
		}
	}
	return false
}

func (m *Mod) setHistorySwipeOffset(id string, offset float32) {
	row := m.node("chat-" + id)
	remove := m.node("history-delete-" + id)
	remove.SetHidden(offset == 0)
	m.node("history-row-"+id).SetAttribute("data-swiping", strconv.FormatBool(offset > 0))
	row.SetAttribute("aria-expanded", strconv.FormatBool(offset > 0 && m.historySwipe.openID == id))
	if offset == 0 {
		row.RemoveAttribute("style")
		remove.RemoveAttribute("style")
		return
	}
	width := strconv.FormatFloat(float64(offset), 'f', -1, 32) + "px"
	row.SetAttribute("style", "left: -"+width)
	remove.SetAttribute("style", "width: "+width)
}

func (m *Mod) resetHistorySwipe() {
	if m.historySwipe.press.horizontal {
		if scroll := m.listScroll("history-scroll"); scroll != nil {
			scroll.DisableDrag = false
		}
	}
	m.historySwipe.reset(m.setHistorySwipeOffset)
}

func (m *Mod) deleteChat(id string) {
	var chat *conversation
	for _, c := range m.chats {
		if c.id == id && c.project == m.settings.ActiveProject {
			chat = c
			break
		}
	}
	if chat == nil {
		return
	}
	if err := m.store.deleteChat(id); err != nil {
		m.historyError(m.tr("history.deleteFailed", err))
		return
	}
	chat.deleted = true
	if chat.cancel != nil {
		chat.cancel()
		chat.cancel = nil
		m.syncReplyStatus()
	}
	for i, c := range m.chats {
		if c == chat {
			m.chats = slices.Delete(m.chats, i, i+1)
			break
		}
	}
	if m.active == chat {
		m.showChat(m.blank)
	}
	m.renderHistory()
}

func (m *Mod) openChat(c *conversation) {
	m.setPanel(false)
	if c == m.active {
		return
	}
	m.showChat(c)
}

func (m *Mod) showChat(c *conversation) {
	m.active = c
	m.renderTranscript()
	m.setPrompt(c.draft)
	m.updateComposer()
	m.scrollTranscript = true
}

func (m *Mod) renderTranscript() {
	m.clearSelection()
	clear(m.messageText)
	c := m.active
	m.answerView = nil
	clear(m.reasoningViews)
	clear(m.toolViews)
	clear(m.toolGroups)
	clear(m.compactionViews)
	clear(m.userMessageViews)
	m.messageEditor = nil
	m.node("transcript").Clear()
	m.images.clearThumbnails()
	m.renderAttachments()
	m.node("empty").SetHidden(len(c.Messages) > 0)
	for i, msg := range c.Messages {
		live := c.cancel != nil && c.answer == i
		v := m.appendMessage(msg, i, live)
		if live {
			m.answerView = v
		}
	}
}

// Prefer the latest saved workspace artifact or the original embedded
// attachment. A file name alone is not evidence that a workspace file exists.
func historyFile(c *conversation) (string, *attachment) {
	for i := len(c.Messages) - 1; i >= 0; i-- {
		msg := &c.Messages[i]
		if n := len(msg.Files); n > 0 {
			file := &msg.Files[n-1]
			return file.Name, file
		}
		for j := len(msg.Parts) - 1; j >= 0; j-- {
			part := &msg.Parts[j]
			if part.kind != partTool || part.tool.Status != toolComplete {
				continue
			}
			switch part.tool.caption().Key {
			case "tool.patchFiles", "tool.createFile", "tool.writeFile", "tool.editFile", "tool.moveFile":
				for line := range strings.SplitSeq(part.tool.Output, "\n") {
					path, ok := strings.CutPrefix(line, fileSavedPrefix)
					if !ok {
						path, ok = strings.CutPrefix(line, fileMovedPrefix)
					}
					if ok {
						if name, err := workspaceTarget(".", path); err == nil {
							return name, nil
						}
					}
				}
			}
		}
	}
	return "", nil
}

func (m *Mod) openHistoryFile(c *conversation) {
	name, file := historyFile(c)
	if name == "" {
		return
	}
	if file == nil {
		m.openWorkspaceLink(name)
	} else if file.Image {
		m.openChatImage(*file)
	} else {
		m.setDrawerPage(drawerWorkspace)
		w := &workspaceView{fromChat: true, attachment: file}
		m.workspace = w
		if len(file.Data) > maxResourceBytes || !utf8.Valid(file.Data) || bytes.IndexByte(file.Data, 0) >= 0 {
			m.workspaceError(appError("workspace.noPreview"))
		} else {
			w.preview = &workspacePreview{text: string(file.Data)}
			m.node("ws-text").SetText(w.preview.text)
		}
		m.renderWorkspace()
	}
	if m.workspace != nil {
		m.workspace.fromHistory = true
	}
}
