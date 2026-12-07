package chat

import (
	"strconv"
	"strings"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
)

// view is one rendered message row with its DOM handles.
type view struct {
	row               module.HTMLNode
	text              module.HTMLNode
	reasoningToggle   module.HTMLNode
	reasoningContent  module.HTMLNode
	reasoningExpanded bool
	reasoningText     string
	shownReasoning    string
	shownAnswer       string
}

func (m *Mod) template(id string) module.HTMLNode {
	node, _ := m.document.FindByID(id)
	return node
}

func (m *Mod) child(parent module.HTMLNode, id string) module.HTMLNode {
	node, _ := parent.FindByID(id)
	return node
}

const promptMaxRows = 5

func (m *Mod) resizePrompt(value string) {
	rows := strings.Count(value, "\n") + 1
	if value != "" && rows < promptMaxRows {
		content := m.context.Content()
		control, _ := content.HTMLControl(content.Root(), "prompt")
		entity, _ := content.FindPart[ui.ValuePart, scene.Text2D](control)
		if visual := content.Ref[scene.Text2D](entity); visual != nil {
			// Use the textarea's own font and wrap width, before the renderer
			// copies this edit into the text visual.
			text := scene.NewText2D(value)
			text.Font, text.FontSize, text.DPI = visual.Font, visual.FontSize, visual.DPI
			text.WrapMode, text.WrapWidth = visual.WrapMode, visual.WrapWidth
			text.LineHeight, text.TabWidth = visual.LineHeight, visual.TabWidth
			rows = max(rows, scene.TextLineCount2D(&text))
		}
	}
	m.node("prompt").SetAttribute("rows", strconv.Itoa(min(rows, promptMaxRows)))
}

// appendMessage renders one message row and keeps its handles for streaming.
func (m *Mod) appendMessage(msg message) *view {
	m.node("empty").SetHidden(true)
	row := m.template("tpl-message").Clone()
	row.RemoveAttribute("id")
	if !m.node("transcript").Append(row) {
		return nil
	}
	row.SetHidden(false)
	row.SetAttribute("class", "message "+msg.Role)
	v := &view{row: row, text: m.child(row, "msg-text")}
	if msg.Role == "assistant" {
		id := "reasoning-toggle-" + strconv.Itoa(len(m.reasoningViews))
		v.reasoningToggle = m.child(row, "reasoning-toggle")
		v.reasoningContent = m.child(row, "reasoning-content")
		v.reasoningToggle.SetAttribute("id", id)
		v.reasoningContent.SetAttribute("id", id+"-content")
		v.reasoningToggle.SetAttribute("aria-controls", id+"-content")
		m.reasoningViews[id] = v
		m.renderReasoning(v, msg.Reasoning, msg.Pending)
	}
	if msg.Role == "system" {
		v.text.SetText(msg.Text)
		v.text.SetHidden(msg.Text == "")
	} else {
		v.text.SetAttribute("class", "message-text markdown")
		m.renderMessageText(v, msg.Text)
	}
	files := m.child(row, "msg-files")
	files.SetHidden(len(msg.Files) == 0)
	for _, file := range msg.Files {
		m.renderFile(files, file)
	}
	return v
}

func (m *Mod) renderMessageText(v *view, text string) {
	if v.shownAnswer == text {
		return
	}
	v.shownAnswer = text
	v.text.SetHidden(strings.TrimSpace(text) == "")
	m.renderMarkdown(v.text, text)
}

func (m *Mod) renderReasoning(v *view, text string, thinking bool) {
	v.reasoningText = text
	available := strings.TrimSpace(text) != ""
	m.child(v.row, "msg-reasoning").SetHidden(!available && !thinking)
	label := "已思考"
	if thinking {
		label = "正在思考"
	}
	m.child(v.row, "reasoning-label").SetText(label)
	m.child(v.row, "reasoning-spinner").SetHidden(!thinking)
	m.child(v.row, "reasoning-check").SetHidden(thinking)
	m.renderReasoningContent(v)
}

func (m *Mod) renderReasoningContent(v *view) {
	v.reasoningToggle.SetAttribute("aria-expanded", strconv.FormatBool(v.reasoningExpanded))
	v.reasoningContent.SetHidden(!v.reasoningExpanded)
	if !v.reasoningExpanded {
		return
	}
	text := v.reasoningText
	if strings.TrimSpace(text) == "" {
		text = "等待思考内容…"
	}
	if text != v.shownReasoning {
		v.shownReasoning = text
		m.renderMarkdown(v.reasoningContent, text)
	}
}

func (m *Mod) renderFile(parent module.HTMLNode, file attachment) {
	if file.Image {
		m.images.request(strings.TrimPrefix(file.ThumbURL, thumbPrefix), file.Data)
		image := m.template("tpl-image").Clone()
		parent.Append(image)
		image.SetHidden(false)
		image.SetAttribute("src", file.ThumbURL)
		return
	}
	label := m.template("tpl-file").Clone()
	parent.Append(label)
	label.SetHidden(false)
	label.SetText(file.Name)
}

// renderAttachments redraws the composer attachment chips.
func (m *Mod) renderAttachments() {
	container := m.node("attachments")
	container.Clear()
	for _, file := range m.active.pending {
		chip := m.template("tpl-chip").Clone()
		container.Append(chip)
		chip.SetHidden(false)
		thumb := m.child(chip, "chip-thumb")
		if file.Image {
			thumb.SetHidden(false)
			thumb.SetAttribute("src", file.ThumbURL)
		}
		m.child(chip, "chip-name").SetText(file.Name)
		m.child(chip, "chip-remove").SetAttribute("id", "remove-"+file.ThumbURL)
	}
}

// renderSettings redraws the model labels and settings lists.
func (m *Mod) renderSettings() {
	m.renderPickerLabels()
	m.renderProviders()
	m.renderPlugins()
}

func (m *Mod) renderPlugins() {
	plugins := m.node("plugin-list")
	plugins.Clear()
	m.node("plugins-empty").SetHidden(len(m.settings.Plugins) != 0)
	for _, plugin := range m.settings.Plugins {
		key := plugin.key()
		state, hasServers := m.pluginDiscoveries[key]
		entry := m.template("tpl-plugin").Clone()
		plugins.Append(entry)
		entry.RemoveAttribute("id")
		entry.SetHidden(false)
		m.child(entry, "entry-name").SetText(plugin.Name)
		kind := "插件包"
		if plugin.MCPURL != "" {
			kind = "MCP"
			address := m.child(entry, "entry-address")
			address.SetText(plugin.MCPURL)
			address.SetHidden(false)
		} else if plugin.Version != "" {
			kind += " " + plugin.Version
		}
		status, action := "已启动", "停用"
		switch {
		case !plugin.Enabled:
			status, action = "已停用", "启动"
		case state.cancel != nil:
			status = "正在连接…"
		case state.err != nil:
			status = "连接失败"
			if len(state.tools) > 0 {
				status = strconv.Itoa(len(state.tools)) + " 个工具可用"
			}
			failure := m.child(entry, "entry-error")
			failure.SetText(state.err.Error())
			failure.SetHidden(false)
		case hasServers:
			status = strconv.Itoa(len(state.tools)) + " 个工具"
		}
		m.child(entry, "entry-detail").SetText(kind + " · " + status)
		toggle := m.child(entry, "entry-toggle")
		toggle.SetAttribute("id", "plugin-toggle-"+key)
		toggle.SetText(action)
		toggle.SetAttribute("aria-label", action+" "+plugin.Name)
		remove := m.child(entry, "entry-delete")
		remove.SetAttribute("id", "plugin-delete-"+key)
		remove.SetAttribute("aria-label", "移除 "+plugin.Name)
		refresh := m.child(entry, "entry-refresh")
		refresh.SetAttribute("id", "plugin-refresh-"+key)
		refresh.SetAttribute("aria-label", "刷新 "+plugin.Name+" 的工具")
		refresh.SetHidden(!hasServers || state.cancel != nil)
	}
}

func (m *Mod) transcriptAtBottom() bool {
	content := m.context.Content()
	node, ok := content.HTMLNode(content.Root(), "messages")
	if !ok {
		return true
	}
	area, ok := node.ScrollContainer()
	if !ok {
		return true
	}
	scroll := content.Ref[scene.UIScroll](area)
	return scroll == nil || scroll.ContentSize.Y()-scroll.ViewportSize.Y()+scroll.Position.Y() <= 24
}

// Scroll only after layout has measured the appended Markdown.
func (m *Mod) syncTranscriptScroll() error {
	if !m.scrollTranscript {
		return nil
	}
	m.scrollTranscript = false
	content := m.context.Content()
	if err := content.SyncHTML(); err != nil {
		return err
	}
	node, ok := content.HTMLNode(content.Root(), "messages")
	if ok {
		if area, ok := node.ScrollContainer(); ok {
			if scroll := content.Mut[scene.UIScroll](area); scroll != nil {
				scroll.Position[1] = min(0, scroll.ViewportSize.Y()-scroll.ContentSize.Y())
				scroll.Momentum = mgl32.Vec2{}
			}
		}
	}
	return nil
}
