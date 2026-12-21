package chat

import (
	"slices"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/mgl32"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
)

// view is one rendered message row with its DOM handles.
type view struct {
	row    module.HTMLNode
	parts  []partView
	groups []*toolGroupView
	links  *workspaceLinks
}

type partView struct {
	row       module.HTMLNode
	shownText string
	stream    *markdownStream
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

type toolGroupView struct {
	row                          module.HTMLNode
	id                           string
	start, closedAt              int // Part indices. An open group has closedAt == -1.
	toggle, icon, label, content module.HTMLNode
	expanded                     bool
	phase                        toolCaption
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
func (m *Mod) appendMessage(msg message, index int, live bool) *view {
	m.node("empty").SetHidden(true)
	row := m.template("tpl-message").Clone()
	row.RemoveAttribute("id")
	if !m.node("transcript").Append(row) {
		return nil
	}
	row.SetHidden(false)
	row.SetAttribute("class", "message "+msg.Role)
	v := &view{row: row}
	var text module.HTMLNode
	hasAnalysis := msg.Role == "assistant" && !msg.Resource && !msg.ImageMode
	if hasAnalysis {
		v.links = &workspaceLinks{m: m}
	}
	if hasAnalysis || slices.ContainsFunc(msg.Parts, func(p messagePart) bool {
		return p.kind == partReasoning || p.kind == partTool
	}) {
		m.appendToolGroup(v, 0)
	}
	m.renderMessageParts(v, msg.Parts, live)
	if strings.TrimSpace(msg.Text) != "" {
		text = m.appendMessageText(row, msg.Role != "system")
		text.SetHidden(false)
		if msg.Role == "system" {
			setMessageText(m.template("tpl-markdown"), text, msg.Text)
			m.messageText[text] = msg.Text
		} else {
			m.renderMarkdownStream(text, msg.Text, nil, v.links)
		}
	}
	if msg.ImageMode && msg.Role == "assistant" {
		m.renderGeneratedImages(v, msg, live)
		return v
	}
	files := m.child(row, "msg-files")
	files.SetHidden(len(msg.Files) == 0)
	for _, file := range msg.Files {
		m.renderFile(files, file)
	}
	if msg.Role == "user" {
		m.appendMessageActions(row, text, index, msg)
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
func (m *Mod) renderMessageParts(v *view, parts []messagePart, live bool) {
	group := v.lastGroup()
	for i := max(0, len(v.parts)-1); i < len(parts); i++ {
		part := parts[i]
		if i == len(v.parts) {
			var rendered partView
			thought := part.kind == partReasoning && (part.thinking || strings.TrimSpace(part.text) != "")
			if (thought || part.kind == partTool) && (group == nil || group.closedAt >= 0) {
				group = m.appendToolGroup(v, i)
			}
			switch part.kind {
			case partText:
				rendered.row = m.appendMessageText(v.row, true)
			case partReasoning:
				if thought {
					rendered.reasoning = m.appendReasoning(group.content)
					rendered.row = rendered.reasoning.row
				}
			case partTool:
				rendered.tool = m.appendToolActivity(group.content)
				rendered.row = rendered.tool.row
			case partCompaction:
				rendered.row = m.template("tpl-compaction").Clone()
				rendered.row.RemoveAttribute("id")
				v.row.Append(rendered.row)
				rendered.row.SetHidden(false)
			}
			v.parts = append(v.parts, rendered)
		}
		m.renderPart(&v.parts[i], part, live && i == len(parts)-1, v.links)
		if group != nil && group.closedAt < 0 && part.kind == partText && strings.TrimSpace(part.text) != "" {
			group.closedAt = i
			m.updateToolGroup(group, parts[group.start:i], false)
		}
	}
	if group != nil && group.closedAt < 0 {
		m.updateToolGroup(group, parts[group.start:], live)
	}
}

func (v *view) lastGroup() *toolGroupView {
	if len(v.groups) == 0 {
		return nil
	}
	return v.groups[len(v.groups)-1]
}

func (m *Mod) updateToolGroup(group *toolGroupView, parts []messagePart, live bool) {
	group.phase = analysisPhase(parts, live)
	if !live && !slices.ContainsFunc(parts, func(p messagePart) bool {
		return p.kind == partTool || p.kind == partReasoning && strings.TrimSpace(p.text) != ""
	}) {
		group.toggle.SetAttribute("disabled", "")
		group.toggle.RemoveAttribute("aria-expanded")
		group.content.SetHidden(true)
	} else {
		group.toggle.RemoveAttribute("disabled")
		group.toggle.SetAttribute("aria-expanded", strconv.FormatBool(group.expanded))
		group.content.SetHidden(!group.expanded)
	}
	m.renderToolGroupStatus(group)
}

// The turn stays active between a tool result and the next model response.
func analysisPhase(parts []messagePart, live bool) toolCaption {
	if !live {
		return toolCaption{}
	}
	if len(parts) > 0 {
		last := parts[len(parts)-1]
		if last.kind == partTool && (last.tool.Status == toolRunning || last.tool.Status == toolWaiting) {
			caption := last.tool.caption()
			if caption.Key == "tool.skillNamed" {
				return toolCaption{Key: "tool.skill"}
			}
			if caption == (toolCaption{}) {
				return toolCaption{Key: "tool.resource"}
			}
			return caption
		}
	}
	return toolCaption{Key: "tool.group.thinking"}
}

func (m *Mod) renderPart(v *partView, part messagePart, growing bool, links *workspaceLinks) {
	switch part.kind {
	case partText:
		if v.shownText != part.text {
			v.shownText = part.text
			v.row.SetHidden(strings.TrimSpace(part.text) == "")
			if growing && v.stream == nil {
				v.stream = &markdownStream{}
			}
			m.renderMarkdownStream(v.row, part.text, v.stream, links)
		}
		if !growing {
			v.stream = nil
		}
	case partReasoning:
		if v.reasoning == nil {
			return
		}
		if !part.thinking && strings.TrimSpace(part.text) == "" {
			delete(m.messageText, v.reasoning.content)
			v.reasoning.row.Remove()
			delete(m.reasoningViews, v.reasoning.id)
			*v = partView{}
			return
		}
		m.renderReasoning(v.reasoning, part.text, part.thinking)
	case partTool:
		if v.tool.activity.Status != part.tool.Status {
			links.remember(part.tool)
		}
		m.renderToolActivity(v.tool, part.tool)
	case partCompaction:
		if v.shownText != part.text {
			v.shownText = part.text
			status := compactionStatus(part.text)
			m.compactionViews[v.row] = status
			m.renderCompactionStatus(v.row, status)
		}
	}
}

func (m *Mod) renderCompactionStatus(row module.HTMLNode, status compactionStatus) {
	m.child(row, "compaction-label").SetText(m.tr("compaction." + string(status)))
	m.child(row, "compaction-spinner").SetHidden(status != compactionRunning)
	m.child(row, "compaction-check").SetHidden(status != compactionDone)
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

func (m *Mod) appendToolGroup(v *view, start int) *toolGroupView {
	row := m.template("tpl-tool-group").Clone()
	row.RemoveAttribute("id")
	v.row.Append(row)
	row.SetHidden(false)
	id := "tool-group-toggle-" + strconv.Itoa(len(m.toolGroups))
	group := &toolGroupView{
		row: row, id: id, start: start, closedAt: -1,
		toggle: m.child(row, "tool-group-toggle"), icon: m.child(row, "tool-group-icon"),
		label: m.child(row, "tool-group-label"), content: m.child(row, "tool-group-content"),
	}
	group.toggle.SetAttribute("id", id)
	group.content.SetAttribute("id", id+"-content")
	group.toggle.SetAttribute("aria-controls", id+"-content")
	m.toolGroups[id] = group
	v.groups = append(v.groups, group)
	return group
}

func (m *Mod) renderToolGroupStatus(group *toolGroupView) {
	label := m.tr("tool.group.title")
	accessibleLabel := m.tr("tool.group.done")
	status, icon, class := toolComplete, "check-complete", "icon"
	if group.phase != (toolCaption{}) {
		label = m.tr("tool.group.active", group.phase.text(m.settings.Language))
		accessibleLabel = label
		status, icon, class = toolRunning, "loader-circle", "icon spinner"
	}
	group.toggle.SetAttribute("data-status", string(status))
	group.label.SetText(label)
	group.icon.SetAttribute("src", iconPrefix+icon)
	group.icon.SetAttribute("class", class)
	group.toggle.SetAttribute("aria-label", accessibleLabel)
}

func (activity toolActivity) caption() toolCaption {
	if _, known := translations[activity.Caption.Key]; known {
		return activity.Caption
	}
	return builtinToolCaption(activity.Name)
}

func (m *Mod) renderToolActivity(v *toolView, activity toolActivity) {
	v.activity = activity
	m.child(v.row, "tool-name").SetText(activity.caption().text(m.settings.Language))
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
		links := workspaceLinks{m: m}
		links.remember(v.activity)
		links.setText(m.template("tpl-markdown"), v.output, output)
		m.messageText[v.output] = output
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
		m.images.request(strings.TrimPrefix(file.ThumbURL, thumbPrefix), file.Data, false)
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
			m.images.request(strings.TrimPrefix(file.ThumbURL, thumbPrefix), file.Data, false)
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
	m.renderChatFontSize()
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

func (m *Mod) listScroll(id string) *scene.UIScroll {
	content := m.context.Content()
	if scroller, ok := content.HTMLNode(content.Root(), id); ok {
		if area, ok := scroller.ScrollContainer(); ok {
			return content.Mut[scene.UIScroll](area)
		}
	}
	return nil
}

func (m *Mod) resetListScroll(id string) {
	if scroll := m.listScroll(id); scroll != nil {
		scroll.Position[1] = 0
		scroll.Momentum = mgl32.Vec2{}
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
