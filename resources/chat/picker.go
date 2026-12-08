package chat

import (
	"slices"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/module"
)

type composerPicker int

const (
	pickerClosed composerPicker = iota
	pickerModels
	pickerModelEffort
	pickerToolApproval
)

var knownModels = map[providerProtocol][]string{
	protocolOpenAI:          {"gpt-4o", "gpt-4o-mini", "o4-mini", "claude-sonnet-4", "deepseek-chat"},
	protocolOpenAIResponses: {"gpt-5-mini", "gpt-6.2-sol", "gpt-4o", "o4-mini"},
	protocolClaude:          {"claude-sonnet-4-6", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-opus-5-5"},
	protocolGemini:          {"gemini-3.6-flash", "gemini-3.5-flash-lite", "gemini-3.8-flash", "gemini-4-hydrogen"},
}

var effortOptions = []string{"minimal", "low", "medium", "high"}

func (m *Mod) supportsEffort() bool {
	channel := m.settings.activeProvider()
	switch channel.Protocol {
	case protocolOpenAIResponses:
		return responsesEffort(channel.Model, "low") != ""
	case protocolClaude:
		return claudeSupportsEffort(channel.Model)
	case protocolGemini:
		return geminiThinkingLevel(channel.Model, "low") != ""
	default:
		return true
	}
}

func (m *Mod) setPicker(picker composerPicker) {
	if m.picker == picker {
		return
	}
	if m.picker == pickerModels {
		content := m.context.Content()
		if field, ok := content.HTMLControl(content.Root(), "model-search"); ok {
			content.SetControlValue(field, "")
		}
	}

	m.picker = picker
	models := picker == pickerModels
	modelEffort := picker == pickerModelEffort
	dialog := models || modelEffort
	approval := picker == pickerToolApproval
	if picker != pickerClosed {
		m.setAttachMenu(false)
	}

	m.node("approval-trigger").SetAttribute("aria-expanded", strconv.FormatBool(approval))
	m.node("approval-menu").SetHidden(!approval)
	m.node("approval-scrim").SetHidden(!approval)
	m.node("model-trigger").SetAttribute("aria-expanded", strconv.FormatBool(dialog))
	m.node("model-picker").SetHidden(!dialog)
	m.node("model-search-box").SetHidden(!models)
	m.node("model-results").SetHidden(!models)
	m.node("pick-model-custom").SetHidden(!models)
	m.node("effort-model").SetHidden(!modelEffort)
	m.node("model-efforts").SetHidden(!modelEffort)

	switch picker {
	case pickerModels:
		m.node("model-title").SetText(m.tr("model.choose"))
		m.renderModelList("")
	case pickerModelEffort:
		m.node("model-title").SetText(m.tr("model.effort"))
		m.node("effort-model").SetText(m.settings.activeProvider().Model)
		m.renderEffortList()
	}
}

func (m *Mod) renderPickerLabels() {
	channel := m.settings.activeProvider()
	model := channel.Model
	if model == "" {
		model = m.tr("model.default")
	}
	m.node("model-label").SetText(model)

	buttonLabel := m.tr("model.trigger", model)
	label := ""
	for _, effort := range effortOptions {
		if effort == channel.Effort && m.supportsEffort() {
			label = m.tr("model.effort." + effort)
			buttonLabel += " · " + m.tr("model.effortDetail", label)
			break
		}
	}
	effortLabel := m.node("effort-label")
	effortLabel.SetText(label)
	effortLabel.SetHidden(label == "")
	m.node("model-trigger").SetAttribute("aria-label", buttonLabel)
}

type modelChoice struct {
	channelID string
	model     string
}

func (m *Mod) renderModelList(query string) {
	list := m.node("model-list")
	list.Clear()
	query = strings.ToLower(strings.TrimSpace(query))
	active := m.settings.activeProvider()
	m.modelChoices = m.modelChoices[:0]
	for _, channel := range m.settings.Channels {
		if !channel.Enabled {
			continue
		}
		for _, model := range channel.Models {
			label := model + " · " + channel.Name
			if strings.Contains(strings.ToLower(label), query) {
				id := "pick-model-" + strconv.Itoa(len(m.modelChoices))
				m.modelChoices = append(m.modelChoices, modelChoice{channel.ID, model})
				m.appendPickerOption(list, id, label, channel.ID == active.ID && model == active.Model)
			}
		}
	}
	m.node("model-empty").SetHidden(len(m.modelChoices) != 0)
	if query == "" {
		m.node("model-empty").SetText(m.tr("model.none"))
	} else {
		m.node("model-empty").SetText(m.tr("model.noMatches"))
	}
}

func (m *Mod) renderEffortList() {
	list := m.node("model-efforts")
	list.Clear()
	channel := m.settings.activeProvider()
	for _, effort := range effortOptions {
		m.appendPickerOption(list, "model-effort-"+effort, m.tr("model.effort."+effort), effort == channel.Effort)
	}
}

func (m *Mod) appendPickerOption(list module.HTMLNode, id, label string, selected bool) {
	option := m.template("tpl-picker-option").Clone()
	list.Append(option)
	option.SetHidden(false)
	option.SetAttribute("id", id)
	option.SetAttribute("aria-pressed", strconv.FormatBool(selected))
	m.child(option, "option-label").SetText(label)
	m.child(option, "option-check").SetHidden(!selected)
	if selected {
		option.SetAttribute("class", "picker-option selected")
	}
}

func (m *Mod) chooseModel(id string) {
	index, err := strconv.Atoi(id)
	if err != nil || index < 0 || index >= len(m.modelChoices) {
		return
	}
	choice := m.modelChoices[index]
	channel, ok := m.savedProvider(choice.channelID)
	if !ok || !channel.Enabled {
		return
	}
	channel.Model = choice.model
	if !m.savePickerSelection(channel) {
		return
	}
	m.loadActiveSecret()
	if m.supportsEffort() {
		m.setPicker(pickerModelEffort)
	} else {
		m.setPicker(pickerClosed)
	}
}

func (m *Mod) chooseEffort(effort string) {
	channel := m.settings.activeProvider()
	channel.Effort = effort
	if m.savePickerSelection(channel) {
		m.setPicker(pickerClosed)
	}
}

func (m *Mod) savePickerSelection(channel providerChannel) bool {
	settings := m.settings
	index := slices.IndexFunc(settings.Channels, func(p providerChannel) bool { return p.ID == channel.ID })
	if index < 0 {
		return false
	}
	settings.Channels = slices.Clone(settings.Channels)
	settings.Channels[index] = channel
	settings.ActiveChannel = channel.ID
	if err := m.store.save(settings); err != nil {
		m.appendSystem(m.tr("model.saveFailed", err))
		m.setPicker(pickerClosed)
		return false
	}
	m.settings = settings
	m.renderPickerLabels()
	return true
}
