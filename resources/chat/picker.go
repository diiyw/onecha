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

func (p providerChannel) imageMode() bool {
	model := lookupPickerModel(p.Model)
	return p.Protocol != protocolClaude && model.imageOutput && (model.imageOnly || !p.TextOnly)
}

func (m *Mod) supportsEffort() bool {
	channel := m.settings.activeProvider()
	if channel.imageMode() {
		return false
	}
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
	var provider string
	if model == "" {
		model = m.tr("model.default")
	} else {
		provider = lookupPickerModel(model).family.provider
	}
	m.renderModelMark(m.node("model-trigger-mark"), m.node("model-trigger-icon"), provider)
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
	m.renderImageMode(channel)
}

func (m *Mod) renderImageMode(channel providerChannel) {
	model := lookupPickerModel(channel.Model)
	active := channel.imageMode()
	button := m.node("image-mode")
	button.SetHidden(!model.imageOutput || model.imageOnly || channel.Protocol == protocolClaude)
	button.SetAttribute("aria-pressed", strconv.FormatBool(active))
	m.node("image-mode-label").SetHidden(!active || !model.imageOnly)
	m.renderImageModeIcons(active)
	m.node("approval-anchor").SetHidden(active)
	m.node("attach-anchor").SetHidden(active && !slices.Contains(model.capabilities, "image"))
	m.node("attach-file").SetHidden(active)
	prompt, send, attach := "prompt.placeholder", "composer.send", "attachment.add"
	if active {
		prompt, send, attach = "image.prompt", "image.generate", "image.addReference"
	}
	m.node("prompt").SetAttribute("placeholder", m.tr(prompt))
	m.node("send").SetAttribute("aria-label", m.tr(send))
	m.node("attach").SetAttribute("aria-label", m.tr(attach))
}

func (m *Mod) renderImageModeIcons(active bool) {
	icon := iconPrefix + "image-sparkle-active"
	if m.settings.LightTheme {
		icon += "-light"
	}
	m.node("image-mode-label-icon").SetAttribute("src", icon)
	if !active {
		icon = iconPrefix + "image-sparkle"
	}
	m.node("image-mode-icon").SetAttribute("src", icon)
}

func (m *Mod) toggleImageMode() {
	channel := m.settings.activeProvider()
	model := lookupPickerModel(channel.Model)
	if !model.imageOutput || model.imageOnly || channel.Protocol == protocolClaude {
		return
	}
	channel.TextOnly = !channel.TextOnly
	m.savePickerSelection(channel)
}

type modelChoice struct {
	channelID    string
	model        string
	channelName  string
	capabilities []string
}

func (m *Mod) renderModelList(query string) {
	m.resetListScroll("model-results")
	list := m.node("model-list")
	list.Clear()
	query = strings.ToLower(strings.TrimSpace(query))
	other := m.tr("model.other")
	var families []pickerFamily
	groups := make(map[string][]modelChoice)
	for _, channel := range m.settings.Channels {
		if !channel.Enabled {
			continue
		}
		for _, model := range channel.Models {
			label := model + " · " + channel.Name
			entry := lookupPickerModel(model)
			capabilities := entry.capabilities
			if entry.imageOutput && channel.Protocol != protocolClaude {
				capabilities = append(slices.Clip(capabilities), "generation")
				label += " · " + m.tr("model.capability.generation")
			}
			family := entry.family
			if family.name == "" {
				family.name = other
			}
			if query != "" && !strings.Contains(strings.ToLower(label), query) && !strings.Contains(strings.ToLower(family.name), query) {
				continue
			}
			if family.name != other && len(groups[family.name]) == 0 {
				families = append(families, family)
			}
			groups[family.name] = append(groups[family.name], modelChoice{channel.ID, model, channel.Name, capabilities})
		}
	}
	if len(groups[other]) > 0 {
		families = append(families, pickerFamily{name: other})
	}

	active := m.settings.activeProvider()
	m.modelChoices = m.modelChoices[:0]
	for _, family := range families {
		group := m.appendModelGroup(list, family)
		for _, choice := range groups[family.name] {
			id := "pick-model-" + strconv.Itoa(len(m.modelChoices))
			m.modelChoices = append(m.modelChoices, choice)
			selected := choice.channelID == active.ID && choice.model == active.Model
			m.appendModelOption(group, id, choice, selected)
		}
	}
	m.node("model-empty").SetHidden(len(m.modelChoices) != 0)
	if query == "" {
		m.node("model-empty").SetText(m.tr("model.none"))
	} else {
		m.node("model-empty").SetText(m.tr("model.noMatches"))
	}
}

func (m *Mod) appendModelOption(group module.HTMLNode, id string, choice modelChoice, selected bool) {
	option := m.appendPickerOption(group, id, choice.model, selected)
	channel := m.child(option, "option-channel")
	channel.RemoveAttribute("id")
	channel.SetText("· " + choice.channelName)
	channel.SetHidden(false)
	label := choice.model + " · " + choice.channelName
	if len(choice.capabilities) > 0 {
		label += " · " + m.appendModelCapabilities(option, choice.capabilities)
	}
	option.SetAttribute("aria-label", label)
}

func (m *Mod) appendModelCapabilities(option module.HTMLNode, capabilities []string) string {
	icons := m.template("tpl-model-capabilities").Clone()
	icons.RemoveAttribute("id")
	icons.SetHidden(false)
	names := make([]string, 0, len(capabilities))
	var suffix string
	if m.settings.LightTheme {
		suffix = "-light"
	}
	for _, capability := range capabilities {
		names = append(names, m.tr("model.capability."+capability))
		item := m.template("tpl-model-capability").Clone()
		item.RemoveAttribute("id")
		item.SetHidden(false)
		item.SetAttribute("class", "model-capability capability-"+capability)
		if capability == "generation" {
			item.SetText(m.tr("image.mode"))
			icons.Append(item)
			continue
		}
		icon := m.child(item, "capability-icon")
		icon.RemoveAttribute("id")
		icon.SetAttribute("src", "icon://model-"+capability+suffix)
		icons.Append(item)
	}
	description := strings.Join(names, " · ")
	tip := m.child(icons, "capability-tip")
	tip.RemoveAttribute("id")
	tip.SetText(description)
	option.Append(icons)
	return description
}

func (m *Mod) appendModelGroup(list module.HTMLNode, family pickerFamily) module.HTMLNode {
	group := m.template("tpl-model-group").Clone()
	group.RemoveAttribute("id")
	group.SetHidden(false)
	group.SetAttribute("aria-label", family.name)
	mark := m.child(group, "model-group-mark")
	mark.RemoveAttribute("id")
	icon := m.child(group, "model-group-icon")
	icon.RemoveAttribute("id")
	m.renderModelMark(mark, icon, family.provider)
	heading := m.child(group, "model-group-name")
	heading.RemoveAttribute("id")
	heading.SetText(family.name)
	list.Append(group)
	return group
}

func (m *Mod) renderModelMark(mark, icon module.HTMLNode, provider string) {
	if src := m.providerLogo(provider); src != "" {
		mark.SetAttribute("class", "model-mark provider-logo")
		icon.RemoveAttribute("class")
		icon.SetAttribute("src", src)
		return
	}
	mark.SetAttribute("class", "model-mark")
	icon.SetAttribute("class", "icon")
	icon.SetAttribute("src", "icon://model")
}

func (m *Mod) renderEffortList() {
	list := m.node("model-efforts")
	list.Clear()
	channel := m.settings.activeProvider()
	for _, effort := range effortOptions {
		m.appendPickerOption(list, "model-effort-"+effort, m.tr("model.effort."+effort), effort == channel.Effort)
	}
}

func (m *Mod) appendPickerOption(list module.HTMLNode, id, label string, selected bool) module.HTMLNode {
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
	return option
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
	if channel.Model != choice.model {
		channel.TextOnly = false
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
