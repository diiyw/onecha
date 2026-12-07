package chat

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

// Each conversation has its own file. Drafts, picked files and a running reply
// stay with their conversation while the user browses another one.
type conversation struct {
	id       string
	Updated  time.Time
	Messages []message
	deleted  bool
	draft    string
	pending  []attachment
	cancel   context.CancelFunc
	answer   int
}

const chatHistoryVersion = 1

// chatRecord is one line in a conversation's JSONL file. Reasoning gets its
// own record so it can be rendered and evolved independently from the answer.
type chatRecord struct {
	Type         string       `json:"type"`
	Version      int          `json:"version,omitempty"`
	ID           string       `json:"id,omitempty"`
	Updated      time.Time    `json:"updated,omitempty"`
	Draft        string       `json:"draft,omitempty"`
	PendingFiles []attachment `json:"pendingFiles,omitempty"`
	Role         string       `json:"role,omitempty"`
	Text         string       `json:"text,omitempty"`
	Files        []attachment `json:"files,omitempty"`
	Pending      bool         `json:"pending,omitempty"`
	Error        string       `json:"error,omitempty"`
}

func (c *conversation) title() string {
	for _, msg := range c.Messages {
		if msg.Role == "user" {
			if title := strings.Join(strings.Fields(msg.Text), " "); title != "" {
				runes := []rune(title)
				if len(runes) > 40 {
					return string(runes[:40]) + "…"
				}
				return title
			}
			if len(msg.Files) > 0 {
				return msg.Files[0].Name
			}
		}
	}
	return "新聊天"
}

func (s *store) historyDir() string {
	return filepath.Join(filepath.Dir(s.path), "history")
}

func (s *store) chatPath(id string) string {
	return filepath.Join(s.historyDir(), id+".jsonl")
}

func (s *store) loadHistory() ([]*conversation, error) {
	files, err := os.ReadDir(s.historyDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var chats []*conversation
	var readErr error
	for _, file := range files {
		if file.IsDir() || filepath.Ext(file.Name()) != ".jsonl" {
			continue
		}
		id := strings.TrimSuffix(file.Name(), ".jsonl")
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
	reasoning := make(map[string]string)
	messageIDs := make(map[string]int)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 64<<20)
	line := 0
	meta := false
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(scanner.Text())
		if text == "" {
			continue
		}
		var record chatRecord
		if err := json.Unmarshal([]byte(text), &record); err != nil {
			return nil, fmt.Errorf("第 %d 行无法解析：%w", line, err)
		}
		switch record.Type {
		case "meta":
			if meta || record.Version != chatHistoryVersion {
				return nil, fmt.Errorf("第 %d 行的聊天记录版本不受支持", line)
			}
			meta = true
			chat.Updated = record.Updated
			chat.draft = record.Draft
			chat.pending = record.PendingFiles
		case "reasoning":
			if record.ID == "" {
				return nil, fmt.Errorf("第 %d 行缺少思考内容 ID", line)
			}
			reasoning[record.ID] += record.Text
		case "message":
			if record.ID == "" || record.Role == "" {
				return nil, fmt.Errorf("第 %d 行缺少消息字段", line)
			}
			messageIDs[record.ID] = len(chat.Messages)
			chat.Messages = append(chat.Messages, message{
				Role: record.Role, Text: record.Text, Files: record.Files,
				Pending: record.Pending, Error: record.Error,
			})
		default:
			return nil, fmt.Errorf("第 %d 行的记录类型无效：%q", line, record.Type)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !meta {
		return nil, errors.New("聊天记录缺少 meta 行")
	}
	for id, index := range messageIDs {
		chat.Messages[index].Reasoning = reasoning[id]
	}
	return chat, nil
}

func (chat *conversation) records() []chatRecord {
	records := []chatRecord{{
		Type: "meta", Version: chatHistoryVersion, Updated: chat.Updated,
		Draft: chat.draft, PendingFiles: chat.pending,
	}}
	for index, msg := range chat.Messages {
		id := strconv.Itoa(index)
		if msg.Reasoning != "" {
			records = append(records, chatRecord{Type: "reasoning", ID: id, Text: msg.Reasoning})
		}
		records = append(records, chatRecord{
			Type: "message", ID: id, Role: msg.Role, Text: msg.Text,
			Files: msg.Files, Pending: msg.Pending, Error: msg.Error,
		})
	}
	return records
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
	encoder := json.NewEncoder(file)
	for _, record := range chat.records() {
		if err := encoder.Encode(record); err != nil {
			file.Close()
			return err
		}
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

func (m *Mod) loadHistory() {
	var err error
	m.chats, err = m.store.loadHistory()
	if err != nil {
		m.historyError("部分聊天记录读取失败：" + err.Error())
	}
	m.renderHistory()
}

func (m *Mod) historyError(text string) {
	node := m.node("history-status")
	node.SetText(text)
	node.SetHidden(false)
}

func (m *Mod) saveChat(chat *conversation) {
	if err := m.store.saveChat(chat); err != nil {
		m.historyError("聊天记录保存失败：" + err.Error())
	}
}

func (m *Mod) recordTurn(chat *conversation) {
	if chat.id == "" {
		chat.id = rand.Text()
		m.blank = &conversation{}
	} else {
		for i, c := range m.chats {
			if chat == c {
				m.chats = append(m.chats[:i], m.chats[i+1:]...)
				break
			}
		}
	}
	chat.Updated = time.Now()
	m.chats = append([]*conversation{chat}, m.chats...)
	m.saveChat(chat)
}

func (m *Mod) renderHistory() {
	m.resetHistorySwipe()
	for _, group := range []string{"today", "yesterday", "earlier"} {
		m.node("history-" + group).SetHidden(true)
		m.node("history-" + group + "-list").Clear()
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	query := m.historyQuery
	found := false
	for _, c := range m.chats {
		title := c.title()
		if query != "" && !strings.Contains(strings.ToLower(title), query) && !c.matchesHistory(query) {
			continue
		}
		found = true
		group, timestamp := historyDate(c.Updated.In(today.Location()), today)
		row := m.template("tpl-history").Clone()
		row.SetAttribute("id", "history-row-"+c.id)
		open := m.child(row, "history-open")
		open.SetAttribute("id", "chat-"+c.id)
		open.SetAttribute("aria-label", "打开聊天 "+title)
		m.child(row, "history-title").SetText(title)
		preview := m.child(row, "history-preview")
		preview.SetAttribute("id", "history-preview-"+c.id)
		preview.SetText(c.historyPreview())
		m.child(row, "history-time").SetText(timestamp)
		deleteID := "history-delete-" + c.id
		open.SetAttribute("aria-controls", deleteID)
		remove := m.child(row, "history-delete")
		remove.SetAttribute("id", deleteID)
		remove.SetAttribute("aria-label", "删除聊天 "+title)
		if c == m.active {
			row.SetAttribute("class", "history-item current")
			open.SetAttribute("aria-current", "true")
		}
		row.SetHidden(false)
		m.node("history-" + group).SetHidden(false)
		m.node("history-" + group + "-list").Append(row)
	}
	empty := m.node("history-empty")
	empty.SetHidden(found)
	if query == "" {
		empty.SetText("暂无聊天记录")
	} else {
		empty.SetText("未找到匹配的聊天")
	}
}

func historyDate(updated, today time.Time) (group, label string) {
	switch {
	case updated.IsZero():
		return "earlier", ""
	case !updated.Before(today):
		return "today", updated.Format("15:04")
	case !updated.Before(today.AddDate(0, 0, -1)):
		return "yesterday", "昨天 " + updated.Format("15:04")
	case updated.Year() == today.Year():
		return "earlier", updated.Format("1月2日")
	default:
		return "earlier", updated.Format("2006/01/02")
	}
}

func (c *conversation) matchesHistory(query string) bool {
	for _, msg := range c.Messages {
		if msg.Role != "user" && msg.Role != "assistant" {
			continue
		}
		if strings.Contains(strings.ToLower(msg.Text), query) {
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

func (c *conversation) historyPreview() string {
	for i := len(c.Messages) - 1; i >= 0; i-- {
		msg := c.Messages[i]
		if msg.Role != "user" && msg.Role != "assistant" {
			continue
		}
		text := msg.Text
		if before, _, hasCode := strings.Cut(text, "```"); hasCode {
			text = strings.TrimSpace(before)
			if text == "" {
				return "代码片段"
			}
		}
		text = strings.Join(strings.Fields(text), " ")
		if text != "" {
			runes := []rune(text)
			if len(runes) > 120 {
				return string(runes[:120]) + "…"
			}
			return text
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
	if scroll := m.historyScroll(); scroll != nil {
		scroll.Position[1] = 0
		scroll.Momentum = [2]float32{}
	}
	m.renderHistory()
}

func (m *Mod) historyScroll() *scene.UIScroll {
	content := m.context.Content()
	if scroller, ok := content.HTMLNode(content.Root(), "history-scroll"); ok {
		if area, ok := scroller.ScrollContainer(); ok {
			return content.Mut[scene.UIScroll](area)
		}
	}
	return nil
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
		if scroll := m.historyScroll(); scroll != nil {
			// The scroll container otherwise cancels touch capture once it
			// sees vertical travel, even when the gesture is mostly sideways.
			scroll.DisableDrag = swipe.press.horizontal
		}
	}
	return false
}

func (m *Mod) setHistorySwipeOffset(id string, offset float32) {
	row := m.node("chat-" + id)
	m.node("history-delete-" + id).SetHidden(offset == 0)
	row.SetAttribute("aria-expanded", strconv.FormatBool(offset > 0 && m.historySwipe.openID == id))
	if offset == 0 {
		row.RemoveAttribute("style")
		return
	}
	row.SetAttribute("style", "left: "+strconv.FormatFloat(-float64(offset), 'f', -1, 32)+"px")
}

func (m *Mod) resetHistorySwipe() {
	if m.historySwipe.press.horizontal {
		if scroll := m.historyScroll(); scroll != nil {
			scroll.DisableDrag = false
		}
	}
	m.historySwipe.reset(m.setHistorySwipeOffset)
}

func (m *Mod) deleteChat(id string) {
	var chat *conversation
	for _, c := range m.chats {
		if c.id == id {
			chat = c
			break
		}
	}
	if chat == nil {
		return
	}
	if err := m.store.deleteChat(id); err != nil {
		m.historyError("聊天记录删除失败：" + err.Error())
		return
	}
	chat.deleted = true
	if chat.cancel != nil {
		chat.cancel()
		chat.cancel = nil
	}
	for i, c := range m.chats {
		if c == chat {
			m.chats = append(m.chats[:i], m.chats[i+1:]...)
			break
		}
	}
	if m.active == chat {
		m.active = m.blank
		m.answerView = nil
		clear(m.reasoningViews)
		m.node("transcript").Clear()
		m.node("empty").SetHidden(len(m.active.Messages) > 0)
		m.setPrompt(m.active.draft)
		m.renderAttachments()
		m.updateComposer()
		m.scrollTranscript = true
	}
	m.renderHistory()
}

func (m *Mod) openChat(c *conversation) {
	m.setPanel(false)
	if c == m.active {
		return
	}
	m.active = c
	m.answerView = nil
	clear(m.reasoningViews)
	m.node("transcript").Clear()
	m.node("empty").SetHidden(len(c.Messages) > 0)
	for i, msg := range c.Messages {
		streaming := c.cancel != nil && c.answer == i
		msg.Pending = streaming && msg.Pending
		v := m.appendMessage(msg)
		if streaming {
			m.answerView = v
		}
	}
	m.setPrompt(c.draft)
	m.renderAttachments()
	m.updateComposer()
	m.scrollTranscript = true
}
