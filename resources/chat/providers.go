package chat

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"onecha.local/app/resources/chat/host"
)

type providerDraft struct {
	channel    providerChannel
	returnPage drawerPage
	request    uint64
	cancel     context.CancelFunc
	saving     bool
}

func (m *Mod) openProviderForm(channel providerChannel) {
	returnPage := drawerClosed
	if channel.ID != "" {
		returnPage = drawerProviders
	}
	m.openProviderFormAt(channel, returnPage)
}

func (m *Mod) openProviderFormAt(channel providerChannel, returnPage drawerPage) {
	m.providerDraft = providerDraft{channel: channel, returnPage: returnPage}
	editing := channel.ID != ""
	title, placeholder := "配置自定义模型", "输入 API Key"
	if returnPage == drawerProviders && !editing {
		title = "添加供应商"
	}
	if editing {
		title, placeholder = "编辑供应商", "留空则使用已保存的密钥"
		m.loadSecret(channel.secretID())
	} else {
		m.providerDraft.channel.Protocol = protocolOpenAI
	}
	m.setDrawerPage(drawerProviderForm)
	m.node("provider-title").SetText(title)
	m.node("api-key").SetAttribute("placeholder", placeholder)
	m.setFormField("provider-name", channel.Name)
	m.setFormField("base-url", channel.BaseURL)
	m.setFormField("api-key", "")
	m.renderProviderProtocol()
	m.renderDiscoveredModels()
	m.setProviderStatus("")
}

func (m *Mod) setFormField(id, value string) {
	m.values[id] = value
	if id != "api-key" {
		m.node(id).SetAttribute("value", value)
	}
	content := m.context.Content()
	if control, ok := content.HTMLControl(content.Root(), id); ok {
		content.SetControlValue(control, value)
	}
}

func (m *Mod) renderProviderProtocol() {
	protocol := m.providerDraft.channel.Protocol
	openAI := protocol == protocolOpenAI || protocol == protocolOpenAIResponses
	for _, option := range [...]providerProtocol{protocolOpenAI, protocolClaude, protocolGemini} {
		selected := option == protocol || (option == protocolOpenAI && openAI)
		m.node("protocol-"+string(option)).SetAttribute("aria-pressed", strconv.FormatBool(selected))
	}
	response := m.node("provider-response")
	response.SetHidden(!openAI)
	response.SetAttribute("aria-checked", strconv.FormatBool(protocol == protocolOpenAIResponses))
	m.node("base-url").SetAttribute("placeholder", defaultProvider(protocol).BaseURL)
}

func (m *Mod) selectProviderProtocol(protocol providerProtocol) {
	if m.drawerPage != drawerProviderForm || m.providerDraft.saving || protocol == m.providerDraft.channel.Protocol {
		return
	}
	m.providerDraft.channel.Protocol = protocol
	m.renderProviderProtocol()
	m.clearDiscoveredModels()
}

func (m *Mod) closeProviderForm() {
	draft := &m.providerDraft
	if draft.saving {
		return
	}
	m.stopModelDiscovery()
	m.setFormField("api-key", "")
	if draft.returnPage == drawerProviders {
		m.setDrawerPage(drawerProviders)
	} else {
		m.setDrawerPage(drawerClosed)
		m.setPicker(pickerModels)
	}
	m.providerDraft = providerDraft{}
}

func (m *Mod) changeProviderInput(id, value string) {
	previous := m.values[id]
	m.values[id] = value
	if m.drawerPage == drawerProviderForm && (id == "base-url" || id == "api-key") && value != previous {
		m.clearDiscoveredModels()
	}
}

func (m *Mod) clearDiscoveredModels() {
	m.stopModelDiscovery()
	m.providerDraft.channel.Models = nil
	m.renderDiscoveredModels()
	m.setProviderStatus("")
}

func (m *Mod) stopModelDiscovery() {
	if m.providerDraft.cancel != nil {
		m.providerDraft.cancel()
		m.providerDraft.cancel = nil
	}
	m.node("fetch-models").SetText("获取模型")
	m.node("fetch-models").RemoveAttribute("disabled")
}

func (m *Mod) providerInput() (providerChannel, string, error) {
	channel := m.providerDraft.channel
	channel.Name = strings.TrimSpace(m.controlValue("provider-name"))
	channel.BaseURL = strings.TrimSpace(m.controlValue("base-url"))
	if channel.Name == "" {
		return channel, "", fmt.Errorf("请填写供应商名称")
	}
	if _, err := channel.apiBase(); err != nil {
		return channel, "", err
	}
	key := strings.TrimSpace(m.controlValue("api-key"))
	if key == "" {
		old, exists := m.savedProvider(channel.ID)
		if !exists || old.BaseURL != channel.BaseURL || old.Protocol != channel.Protocol {
			return channel, "", fmt.Errorf("请填写 API Key")
		}
	}
	return channel, key, nil
}

func (m *Mod) fetchProviderModels() {
	draft := &m.providerDraft
	if draft.cancel != nil || draft.saving {
		return
	}
	channel, key, err := m.providerInput()
	if err != nil {
		m.setProviderStatus(err.Error())
		return
	}
	if key == "" {
		key = m.secrets[channel.secretID()]
		if key == "" {
			m.setProviderStatus("请填写 API Key")
			return
		}
	}
	m.clearDiscoveredModels()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	m.modelRequest++
	request := m.modelRequest
	draft.request, draft.cancel = request, cancel
	m.node("fetch-models").SetText("正在获取…")
	m.node("fetch-models").SetAttribute("disabled", "")
	go func() {
		models, err := m.llm.listModels(ctx, channel.ProviderConfig, key)
		m.submit(workerResult{kind: "models", request: request, models: models, err: err})
	}()
}

func (m *Mod) applyModelList(result workerResult) {
	draft := &m.providerDraft
	if draft.cancel == nil || draft.request != result.request {
		return
	}
	m.stopModelDiscovery()
	if result.err != nil {
		m.setProviderStatus("获取模型失败：" + result.err.Error())
		return
	}
	if len(result.models) == 0 {
		m.setProviderStatus("接口没有返回可用模型")
		return
	}
	draft.channel.Models = result.models
	m.renderDiscoveredModels()
}

func (m *Mod) renderDiscoveredModels() {
	models := m.providerDraft.channel.Models
	hasModels := len(models) > 0
	m.node("provider-models").SetHidden(!hasModels)
	m.node("provider-model-hint").SetHidden(hasModels)
	count := m.node("provider-model-count")
	count.SetText(strconv.Itoa(len(models)) + " 个模型")
	count.SetHidden(!hasModels)
	list := m.node("provider-model-list")
	list.Clear()
	for _, model := range models {
		item := m.template("tpl-provider-model").Clone()
		list.Append(item)
		item.RemoveAttribute("id")
		item.SetHidden(false)
		item.SetText(model)
	}
}

func (m *Mod) saveProvider() {
	draft := &m.providerDraft
	if draft.saving || draft.cancel != nil || m.loadingDir {
		return
	}
	channel, key, err := m.providerInput()
	if err != nil {
		m.setProviderStatus(err.Error())
		return
	}
	if len(channel.Models) == 0 {
		m.setProviderStatus("请先获取模型")
		return
	}
	if channel.ID == "" {
		channel.ID = rand.Text()
		channel.Enabled = true
	}
	if !slices.Contains(channel.Models, channel.Model) {
		channel.Model = channel.Models[0]
	}
	if key == "" {
		m.commitProvider(channel, "")
		return
	}
	secretID := channel.ID
	if draft.channel.ID != "" {
		// Stage replacement credentials separately until the settings commit succeeds.
		secretID = rand.Text()
		channel.SecretID = secretID
	}
	if !host.Available() {
		if err := m.store.saveSecret(secretID, key); err != nil {
			m.setProviderStatus("无法保存密钥：" + err.Error())
			return
		}
		m.commitProvider(channel, key)
		return
	}
	m.setProviderSaving(true)
	m.setProviderStatus("正在保存…")
	m.queueSecret(secretRequest{kind: host.KindSecretSet, id: secretID, key: key, channel: channel})
}

func (m *Mod) setProviderSaving(saving bool) {
	m.providerDraft.saving = saving
	for _, id := range []string{"provider-name", "base-url", "api-key", "provider-response", "fetch-models", "save-provider", "cancel-provider"} {
		node := m.node(id)
		if saving {
			node.SetAttribute("disabled", "")
		} else {
			node.RemoveAttribute("disabled")
		}
	}
}

func (m *Mod) commitProvider(channel providerChannel, key string) {
	old, editing := m.savedProvider(channel.ID)
	settings := m.settings
	settings.Channels = slices.Clone(settings.Channels)
	if editing {
		index := slices.IndexFunc(settings.Channels, func(p providerChannel) bool { return p.ID == channel.ID })
		settings.Channels[index] = channel
	} else {
		settings.Channels = append(settings.Channels, channel)
		settings.ActiveChannel = settings.activeProvider().ID
	}
	if err := m.store.save(settings); err != nil {
		if key != "" {
			m.removeSecret(channel.secretID())
		}
		m.setProviderStatus("保存失败：" + err.Error())
		return
	}
	m.settings = settings
	if key != "" {
		m.secrets[channel.secretID()] = key
		if editing {
			m.removeSecret(old.secretID())
		}
	}
	m.renderProviders()
	m.renderPickerLabels()
	m.closeProviderForm()
}

func (m *Mod) savedProvider(id string) (providerChannel, bool) {
	for _, channel := range m.settings.Channels {
		if channel.ID == id {
			return channel, true
		}
	}
	return providerChannel{}, false
}

func (m *Mod) toggleProvider(id string) {
	settings := m.settings
	index := slices.IndexFunc(settings.Channels, func(channel providerChannel) bool { return channel.ID == id })
	if index == -1 {
		return
	}
	settings.Channels = slices.Clone(settings.Channels)
	settings.Channels[index].Enabled = !settings.Channels[index].Enabled
	settings.ActiveChannel = settings.activeProvider().ID
	if err := m.store.save(settings); err != nil {
		m.node("providers-status").SetText("保存失败：" + err.Error())
		return
	}
	m.settings = settings
	m.node("providers-status").SetText("")
	m.node("provider-toggle-"+id).SetAttribute("aria-checked", strconv.FormatBool(settings.Channels[index].Enabled))
	m.renderPickerLabels()
	m.loadActiveSecret()
}

func (m *Mod) deleteProvider(id string) {
	if m.loadingDir {
		return
	}
	settings := m.settings
	index := slices.IndexFunc(settings.Channels, func(channel providerChannel) bool { return channel.ID == id })
	if index < 0 {
		return
	}
	secretID := settings.Channels[index].secretID()
	settings.Channels = slices.Delete(slices.Clone(settings.Channels), index, index+1)
	settings.ActiveChannel = settings.activeProvider().ID
	status := m.node("providers-status")
	if err := m.store.save(settings); err != nil {
		status.SetText("删除失败：" + err.Error())
		return
	}
	m.settings = settings
	if !slices.ContainsFunc(settings.Channels, func(channel providerChannel) bool { return channel.secretID() == secretID }) {
		m.removeSecret(secretID)
	}
	status.SetText("")
	m.renderProviders()
	m.renderPickerLabels()
	m.loadActiveSecret()
}

func (m *Mod) renderProviders() {
	m.resetProviderSwipe()
	list := m.node("providers-list")
	list.Clear()
	m.node("providers-empty").SetHidden(len(m.settings.Channels) > 0)
	for _, channel := range m.settings.Channels {
		entry := m.template("tpl-provider").Clone()
		list.Append(entry)
		entry.RemoveAttribute("id")
		entry.SetHidden(false)
		m.child(entry, "entry-row").SetAttribute("id", "provider-row-"+channel.ID)
		m.child(entry, "entry-name").SetText(channel.Name)
		m.child(entry, "entry-detail").SetText(channel.Protocol.label() + " · " + strconv.Itoa(len(channel.Models)) + " 个模型")
		edit := m.child(entry, "entry-edit")
		edit.SetAttribute("id", "provider-edit-"+channel.ID)
		edit.SetAttribute("aria-label", "编辑 "+channel.Name)
		toggle := m.child(entry, "entry-toggle")
		toggle.SetAttribute("id", "provider-toggle-"+channel.ID)
		toggle.SetAttribute("aria-label", channel.Name)
		toggle.SetAttribute("aria-checked", strconv.FormatBool(channel.Enabled))
		remove := m.child(entry, "entry-delete")
		remove.SetAttribute("id", "provider-delete-"+channel.ID)
		remove.SetAttribute("aria-label", "删除 "+channel.Name)
	}
}
