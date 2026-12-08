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
	row   module.HTMLNode
	parts []partView
}

type partView struct {
	text      module.HTMLNode
	shownText string
	reasoning *reasoningView
	tool      *toolView
}

type reasoningView struct {
	row       module.HTMLNode
	toggle    module.HTMLNode
	content   module.HTMLNode
	id        string
	expanded  bool
	thinking  bool
	text      string
	shownText string
}

type toolView struct {
	row      module.HTMLNode
	toggle   module.HTMLNode
	output   module.HTMLNode
	expanded bool
	activity toolActivity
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
	v := &view{row: row}
	m.renderMessageParts(v, msg.Parts)
	if strings.TrimSpace(msg.Text) != "" {
		text := m.appendMessageText(row, msg.Role != "system")
		text.SetHidden(false)
		if msg.Role == "system" {
			text.SetText(msg.Text)
		} else {
			m.renderMarkdown(text, msg.Text)
		}
	}
	files := m.child(row, "msg-files")
	files.SetHidden(len(msg.Files) == 0)
	for _, file := range msg.Files {
		m.renderFile(files, file)
	}
	return v
}

func (m *Mod) appendMessageText(parent module.HTMLNode, markdown bool) module.HTMLNode {
	text := m.template("tpl-message-text").Clone()
	text.RemoveAttribute("id")
	if markdown {
		text.SetAttribute("class", "message-text markdown")
	}
	parent.Append(text)
	return text
}

// Only the last rendered part can still receive text or a status update.
func (m *Mod) renderMessageParts(v *view, parts []messagePart) {
	if last := len(v.parts) - 1; last >= 0 {
		m.renderPart(&v.parts[last], parts[last])
	}
	for _, part := range parts[len(v.parts):] {
		var rendered partView
		switch part.kind {
		case partText:
			rendered.text = m.appendMessageText(v.row, true)
		case partReasoning:
			if part.thinking || strings.TrimSpace(part.text) != "" {
				rendered.reasoning = m.appendReasoning(v.row)
			}
		case partTool:
			rendered.tool = m.appendToolActivity(v.row)
		}
		m.renderPart(&rendered, part)
		v.parts = append(v.parts, rendered)
	}
}

func (m *Mod) renderPart(v *partView, part messagePart) {
	switch part.kind {
	case partText:
		if v.shownText != part.text {
			v.shownText = part.text
			v.text.SetHidden(strings.TrimSpace(part.text) == "")
			m.renderMarkdown(v.text, part.text)
		}
	case partReasoning:
		if v.reasoning == nil {
			return
		}
		if !part.thinking && strings.TrimSpace(part.text) == "" {
			v.reasoning.row.Remove()
			delete(m.reasoningViews, v.reasoning.id)
			v.reasoning = nil
			return
		}
		m.renderReasoning(v.reasoning, part.text, part.thinking)
	case partTool:
		m.renderToolActivity(v.tool, part.tool)
	}
}

func (m *Mod) appendReasoning(parent module.HTMLNode) *reasoningView {
	row := m.template("tpl-reasoning").Clone()
	row.RemoveAttribute("id")
	parent.Append(row)
	row.SetHidden(false)
	id := "reasoning-toggle-" + strconv.Itoa(len(m.reasoningViews))
	v := &reasoningView{
		row: row, id: id, toggle: m.child(row, "reasoning-toggle"), content: m.child(row, "reasoning-content"),
	}
	v.toggle.SetAttribute("id", id)
	v.content.SetAttribute("id", id+"-content")
	v.toggle.SetAttribute("aria-controls", id+"-content")
	m.reasoningViews[id] = v
	return v
}

func (m *Mod) renderReasoning(v *reasoningView, text string, thinking bool) {
	v.text, v.thinking = text, thinking
	label := m.tr("reasoning.done")
	if thinking {
		label = m.tr("reasoning.active")
	}
	m.child(v.row, "reasoning-label").SetText(label)
	m.child(v.row, "reasoning-spinner").SetHidden(!thinking)
	m.child(v.row, "reasoning-check").SetHidden(thinking)
	m.renderReasoningContent(v)
}

func (m *Mod) renderReasoningContent(v *reasoningView) {
	v.toggle.SetAttribute("aria-expanded", strconv.FormatBool(v.expanded))
	v.content.SetHidden(!v.expanded)
	if !v.expanded {
		return
	}
	text := v.text
	if strings.TrimSpace(text) == "" {
		text = m.tr("reasoning.wait")
	}
	if text != v.shownText {
		v.shownText = text
		m.renderMarkdown(v.content, text)
	}
}

func (m *Mod) appendToolActivity(parent module.HTMLNode) *toolView {
	row := m.template("tpl-tool-activity").Clone()
	row.RemoveAttribute("id")
	parent.Append(row)
	row.SetHidden(false)
	tv := &toolView{row: row, toggle: m.child(row, "tool-toggle"), output: m.child(row, "tool-output")}
	id := "tool-toggle-" + strconv.Itoa(len(m.toolViews))
	tv.toggle.SetAttribute("id", id)
	tv.output.SetAttribute("id", id+"-content")
	tv.toggle.SetAttribute("aria-controls", id+"-content")
	m.toolViews[id] = tv
	return tv
}

func (m *Mod) renderToolActivity(v *toolView, activity toolActivity) {
	v.activity = activity
	caption := activity.Caption
	if _, known := translations[caption.Key]; !known {
		caption = builtinToolCaption(activity.Name)
	}
	m.child(v.row, "tool-name").SetText(caption.text(m.settings.Language))
	v.row.SetAttribute("data-status", string(activity.Status))
	m.child(v.row, "tool-status").SetText(m.tr(activity.Status.labelKey()))
	m.child(v.row, "tool-spinner").SetHidden(activity.Status != toolRunning)
	m.child(v.row, "tool-check").SetHidden(activity.Status != toolComplete)
	m.child(v.row, "tool-indicator").SetHidden(activity.Status == toolRunning || activity.Status == toolComplete)
	m.renderToolOutput(v)
}

func (m *Mod) renderToolOutput(v *toolView) {
	v.toggle.SetAttribute("aria-expanded", strconv.FormatBool(v.expanded))
	v.output.SetHidden(!v.expanded)
	if v.expanded {
		output := v.activity.Output
		if output == "" {
			output = m.tr("tool.empty")
			if v.activity.Status == toolRunning || v.activity.Status == toolWaiting {
				output = m.tr("tool.wait")
			}
		}
		v.output.SetText(output)
	}
}

func (status toolStatus) labelKey() string {
	switch status {
	case toolRunning:
		return "tool.running"
	case toolWaiting:
		return "tool.waiting"
	case toolComplete:
		return "tool.complete"
	case toolDenied:
		return "tool.denied"
	case toolStopped:
		return "tool.stopped"
	default:
		return "tool.failed"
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
		remove := m.child(chip, "chip-remove")
		remove.SetAttribute("id", "remove-"+file.ThumbURL)
		remove.SetAttribute("aria-label", m.tr("attachment.removeNamed", file.Name))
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
		kind := m.tr("plugins.package")
		if plugin.MCPURL != "" {
			kind = "MCP"
			address := m.child(entry, "entry-address")
			address.SetText(plugin.MCPURL)
			address.SetHidden(false)
		} else if plugin.Version != "" {
			kind += " " + plugin.Version
		}
		status, action := m.tr("plugins.started"), "disable"
		switch {
		case !plugin.Enabled:
			status, action = m.tr("plugins.disabled"), "enable"
		case state.cancel != nil:
			status = m.tr("plugins.connecting")
		case state.err != nil:
			status = m.tr("plugins.connectFailed")
			if len(state.tools) > 0 {
				status = m.count("plugins.availableTools", len(state.tools))
			}
			failure := m.child(entry, "entry-error")
			failure.SetText(m.settings.Language.errorText(state.err))
			failure.SetHidden(false)
		case hasServers:
			status = m.count("plugins.toolCount", len(state.tools))
		}
		m.child(entry, "entry-detail").SetText(kind + " · " + status)
		toggle := m.child(entry, "entry-toggle")
		toggle.SetAttribute("id", "plugin-toggle-"+key)
		toggle.SetText(m.tr("plugins." + action))
		toggle.SetAttribute("aria-label", m.tr("plugins."+action+"Named", plugin.Name))
		remove := m.child(entry, "entry-delete")
		remove.SetAttribute("id", "plugin-delete-"+key)
		remove.SetText(m.tr("plugins.remove"))
		remove.SetAttribute("aria-label", m.tr("plugins.removeNamed", plugin.Name))
		refresh := m.child(entry, "entry-refresh")
		refresh.SetAttribute("id", "plugin-refresh-"+key)
		refresh.SetText(m.tr("plugins.refresh"))
		refresh.SetAttribute("aria-label", m.tr("plugins.refreshNamed", plugin.Name))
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
