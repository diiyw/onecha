package chat

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

var chatFontSizes = []string{"small", "standard", "large", "xl"}

func (m *Mod) renderChatFontSize() {
	size := m.settings.ChatFontSize
	if !slices.Contains(chatFontSizes, size) {
		size = "standard"
	}
	m.node("app").SetAttribute("data-chat-font-size", size)
	for _, option := range chatFontSizes {
		m.node("chat-font-"+option).SetAttribute("aria-pressed", strconv.FormatBool(option == size))
	}
}

func (m *Mod) setChatFontSize(size string) {
	if m.loadingDir || !slices.Contains(chatFontSizes, size) {
		return
	}
	status := m.node("chat-font-status")
	status.SetHidden(true)
	settings := m.settings
	settings.ChatFontSize = size
	if err := m.store.save(settings); err != nil {
		status.SetText(m.tr("save.failed", err))
		status.SetHidden(false)
		return
	}
	m.settings = settings
	m.scrollTranscript = m.scrollTranscript || m.transcriptAtBottom()
	m.renderChatFontSize()
	// Sync the textarea's new font and wrap width before measuring the draft.
	if m.active.draft != "" && m.context.Content().SyncUI() == nil {
		m.resizePrompt(m.active.draft)
	}
}

func (m *Mod) openChatSettings() {
	channel := m.settings.activeProvider()
	m.setDrawerPage(drawerChatSettings)
	m.node("chat-font-status").SetHidden(true)
	m.node("model-context-form").SetHidden(channel.ID == "")
	status := m.node("model-context-status")
	status.SetHidden(channel.ID != "")
	if channel.ID == "" {
		status.SetText(m.tr("model.none"))
		return
	}
	m.node("model-context-model").SetText(channel.Model)
	options := channel.Compaction[channel.Model]
	for _, field := range []struct {
		id           string
		value        *int
		defaultValue int
	}{
		{"model-context-reserve", options.Reserve, compactionReserve},
		{"model-context-recent", options.KeepRecent, compactionKeepRecent},
	} {
		value := ""
		if field.value != nil {
			value = strconv.Itoa(*field.value)
		}
		m.setFormField(field.id, value)
		m.node(field.id).SetAttribute("placeholder", strconv.Itoa(field.defaultValue))
	}
}

func (m *Mod) saveModelContext() {
	channel := m.settings.activeProvider()
	if channel.ID == "" || m.loadingDir {
		return
	}
	status := m.node("model-context-status")
	var options compactionOptions
	for _, field := range []struct {
		id     string
		target **int
	}{
		{"model-context-reserve", &options.Reserve},
		{"model-context-recent", &options.KeepRecent},
	} {
		if value := strings.TrimSpace(m.controlValue(field.id)); value != "" {
			tokens, err := strconv.Atoi(value)
			if err != nil || tokens < 0 {
				status.SetText(m.tr("model.context.invalid"))
				status.SetHidden(false)
				return
			}
			*field.target = &tokens
		}
	}
	channel.Compaction = maps.Clone(channel.Compaction)
	if options == (compactionOptions{}) {
		delete(channel.Compaction, channel.Model)
	} else {
		if channel.Compaction == nil {
			channel.Compaction = make(map[string]compactionOptions)
		}
		channel.Compaction[channel.Model] = options
	}
	settings := m.settings
	index := slices.IndexFunc(settings.Channels, func(p providerChannel) bool { return p.ID == channel.ID })
	settings.Channels = slices.Clone(settings.Channels)
	settings.Channels[index] = channel
	if err := m.store.save(settings); err != nil {
		status.SetText(m.tr("save.failed", err))
		status.SetHidden(false)
		return
	}
	m.settings = settings
	m.setDrawerPage(drawerSettings)
}
