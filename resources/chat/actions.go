package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"onecha.local/app/resources/chat/host"
)

// send posts the composer content and starts one streaming completion.
func (m *Mod) send() {
	chat := m.active
	if chat.cancel != nil {
		return
	}
	prompt := strings.TrimSpace(chat.draft)
	if prompt == "" && len(chat.pending) == 0 {
		return
	}
	channel := m.settings.activeProvider()
	if channel.ID == "" {
		m.appendSystem("请先配置并开启供应商。")
		return
	}
	provider := channel.ProviderConfig
	apiKey := m.secrets[channel.secretID()]
	if apiKey == "" {
		m.loadSecret(channel.secretID())
		m.appendSystem("无法使用当前供应商的 API Key，请在设置中检查。")
		return
	}

	user := message{Role: "user", Text: prompt, Files: chat.pending}
	chat.pending = nil
	m.renderAttachments()
	m.setPrompt("")
	chat.Messages = append(chat.Messages, user)
	m.appendMessage(user)
	m.recordTurn(chat)

	// Snapshot request inputs before the user can change settings or conversations.
	messages := buildMessages(chat.Messages, m.pluginPrompts())
	model := provider.Model
	tools := m.enabledTools()
	answer := message{Role: "assistant", Pending: true}
	chat.answer = len(chat.Messages)
	chat.Messages = append(chat.Messages, answer)
	m.answerView = m.appendMessage(answer)
	m.scrollTranscript = true
	ctx, cancel := context.WithCancel(context.Background())
	chat.cancel = cancel
	m.updateComposer()
	go m.runCompletion(ctx, apiKey, chat, messages, model, provider, tools)
}

func (m *Mod) runCompletion(ctx context.Context, apiKey string, chat *conversation, messages []chatMessage, model string, provider ProviderConfig, tools map[string]tool) {
	delta := func(text, reasoning string) {
		m.submit(workerResult{kind: "delta", chat: chat, text: text, reasoning: reasoning})
	}
	request := chatRequest{Model: model, Messages: messages, ReasoningEffort: provider.Effort, Tools: chatTools(tools)}
	answer, err := m.llm.stream(ctx, provider, apiKey, request, delta)
	if err == nil && len(answer.ToolCalls) > 0 {
		err = m.runToolCalls(ctx, chat, request, answer, tools, delta, provider, apiKey)
	}
	if ctx.Err() != nil {
		m.submit(workerResult{kind: "done", chat: chat, text: "（已停止）"})
		return
	}
	m.submit(workerResult{kind: "done", chat: chat, err: err})
}

// runToolCalls executes the model's tool calls and asks for a final answer.
func (m *Mod) runToolCalls(ctx context.Context, chat *conversation, request chatRequest, answer chatMessage, tools map[string]tool, delta func(string, string), provider ProviderConfig, apiKey string) error {
	request.Messages = append(request.Messages, answer)
	request.final = true
	clients := make(map[string]*mcpClient)
	for _, call := range answer.ToolCalls {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, ok := tools[call.Function.Name]
		var output string
		failed := !ok
		if !ok {
			output = "未知工具：" + call.Function.Name
		} else {
			result, err := callMCPTool(ctx, clients, entry, json.RawMessage(call.Function.Arguments))
			if err != nil {
				output = "工具调用失败：" + err.Error()
				failed = true
			} else {
				output = result
			}
		}
		m.submit(workerResult{kind: "tool", chat: chat, text: call.Function.Name + "：" + output})
		request.Messages = append(request.Messages, chatMessage{Role: "tool", ToolCallID: call.ID, Name: call.Function.Name, Content: output, toolError: failed})
	}
	_, err := m.llm.stream(ctx, provider, apiKey, request, delta)
	return err
}

func chatTools(tools map[string]tool) []chatTool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]chatTool, 0, len(tools))
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		entry := tools[name]
		schema := entry.Schema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out = append(out, chatTool{Type: "function", Function: chatFunction{Name: name, Description: entry.Description, Parameters: schema}})
	}
	return out
}

func (m *Mod) setPrompt(value string) {
	m.active.draft = value
	content := m.context.Content()
	if control, ok := content.HTMLControl(content.Root(), "prompt"); ok {
		content.SetControlValue(control, value)
	}
	m.resizePrompt(value)
}

// controlValue returns the latest value reported by a form control's events.
func (m *Mod) controlValue(id string) string { return m.values[id] }

// --- attachment picking ---------------------------------------------------

func (m *Mod) pick(image bool) {
	if m.hostPoll != 0 {
		return
	}
	kind := host.KindPickFile
	if image {
		kind = host.KindPickImage
	}
	m.pickChat = m.active
	m.hostPoll = host.Issue(kind, "")
}

func (m *Mod) pluginPrompts() []string {
	var prompts []string
	for _, plugin := range m.settings.Plugins {
		if plugin.Enabled {
			prompts = append(prompts, plugin.Prompts...)
		}
	}
	return prompts
}

func (m *Mod) enabledTools() map[string]tool {
	out := make(map[string]tool)
	for _, plugin := range m.settings.Plugins {
		if !plugin.Enabled {
			continue
		}
		for _, entry := range m.pluginDiscoveries[plugin.key()].tools {
			name := entry.Server + "__" + entry.Name
			if len(name) > 64 || strings.ContainsFunc(name, invalidToolNameRune) {
				digest := sha256.Sum256([]byte(name))
				name = fmt.Sprintf("mcp_%x", digest[:16])
			}
			if other, exists := out[name]; exists && (other.URL != entry.URL || other.Name != entry.Name) {
				digest := sha256.Sum256([]byte(entry.URL + "\x00" + entry.Server + "\x00" + entry.Name))
				name = fmt.Sprintf("mcp_%x", digest[:16])
			}
			out[name] = entry
		}
	}
	return out
}

func invalidToolNameRune(r rune) bool {
	return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
}
