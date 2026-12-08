package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/diiyw/onecha/resources/chat/host"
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
		m.appendSystem(m.tr("chat.providerRequired"))
		return
	}
	apiKey := m.secrets[channel.secretID()]
	if apiKey == "" {
		m.loadSecret(channel.secretID())
		m.appendSystem(m.tr("chat.keyUnavailable"))
		return
	}
	user := message{Role: "user", Text: prompt, Files: chat.pending}
	chat.pending = nil
	m.renderAttachments()
	m.setPrompt("")
	chat.Messages = append(chat.Messages, user)
	m.appendMessage(user)
	m.recordTurn(chat)
	messages := buildMessages(chat.Messages, m.systemPrompts())
	answer := message{Role: "assistant", Parts: []messagePart{{kind: partReasoning, thinking: true}}}
	chat.answer = len(chat.Messages)
	chat.roundStart = 0
	chat.Messages = append(chat.Messages, answer)
	m.answerView = m.appendMessage(answer)
	m.scrollTranscript = true
	ctx, cancel := context.WithCancel(context.Background())
	chat.cancel = cancel
	m.updateComposer()
	r := m.toolRuntime()
	r.approve = func(ctx context.Context, detail string) error { return m.confirmTool(ctx, chat, detail) }
	go m.runCompletion(ctx, apiKey, chat, messages, channel.Model, channel.ProviderConfig, r)
}

const maxToolRounds = 8
const maxToolsPerRound = 16
const maxTurnToolBytes = 128 << 10

func (m *Mod) runCompletion(ctx context.Context, apiKey string, chat *conversation, messages []chatMessage, model string, provider ProviderConfig, r *toolRuntime) {
	defer r.close()
	delta := func(text, reasoning string) {
		m.submit(workerResult{kind: "delta", chat: chat, text: text, reasoning: reasoning})
	}
	request := chatRequest{Model: model, Messages: messages, ReasoningEffort: provider.Effort}
	remaining := maxTurnToolBytes
	var err error
	for round := 0; round <= maxToolRounds; round++ {
		if round > 0 {
			m.submit(workerResult{kind: "round-start", chat: chat})
		}
		request.Tools = chatTools(r.tools)
		var answer chatMessage
		answer, err = m.streamWithRetries(ctx, chat, provider, apiKey, request, delta)
		if err != nil || len(answer.ToolCalls) == 0 {
			break
		}
		if request.final || len(answer.ToolCalls) > maxToolsPerRound {
			err = appError("error.toolLimit")
			break
		}
		request.Messages = append(request.Messages, answer)
		for _, call := range answer.ToolCalls {
			if ctx.Err() != nil {
				break
			}
			entry, ok := r.tools[call.Function.Name]
			args := json.RawMessage(call.Function.Arguments)
			caption := toolCaption{Arg: call.Function.Name}
			if ok {
				caption = r.toolLabel(entry, args)
			}
			activity := toolActivity{Name: caption.text(chinese), Status: toolRunning}
			if caption.Key != "" {
				activity.Caption = caption
			}
			m.submit(workerResult{kind: "tool-start", chat: chat, activity: activity})
			output := "未知工具：" + call.Function.Name
			status := toolFailed
			if ok {
				callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				result, callErr := r.call(callCtx, entry, args)
				cancel()
				output = result
				switch {
				case callErr == nil:
					status = toolComplete
				case errors.Is(callErr, errToolDenied):
					status = toolDenied
				case ctx.Err() != nil:
					status = toolStopped
				}
				if callErr != nil {
					output = strings.TrimSpace(result + "\n工具调用失败：" + callErr.Error())
				}
			}
			if len(output) > remaining {
				output = output[:remaining] + "\n[工具输出已截断]"
				remaining = 0
			} else {
				remaining -= len(output)
			}
			m.submit(workerResult{kind: "tool-done", chat: chat, text: output, toolStatus: status})
			request.Messages = append(request.Messages, chatMessage{Role: "tool", ToolCallID: call.ID, Name: call.Function.Name, Content: output, toolError: status != toolComplete})
		}
		if ctx.Err() != nil {
			break
		}
		request.final = round+1 == maxToolRounds || remaining == 0
	}
	if ctx.Err() != nil {
		m.submit(workerResult{kind: "done", chat: chat, stopped: true})
		return
	}
	m.submit(workerResult{kind: "done", chat: chat, err: err})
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

const defaultSystemPrompt = `你是 OneCha 的助手。需要读取文件、查询当前信息、核实数据或执行操作时，如果有合适的工具，先调用工具，再根据结果推进任务。若用户要求执行操作，请在授权范围内实际执行。
如果不确定有哪些可用工具或技能，调用 list 查找，然后选用与任务相关的工具。读取文件用 use 的 file:// 资源。修改文件前先读取相关片段，再用 edit 提交一个文件中的旧文本和替换文本。旧文本必须在原文件中唯一匹配，必要时带上相邻内容。
根据工具结果继续处理，直到完成任务或遇到无法解决的阻碍。如果调用失败，先看错误信息，能修正参数或改用其他合适工具时继续尝试。最终答复应如实说明已完成和已验证的事项。
能够直接回答、且无需工具查验的问题，直接回答。`

func (m *Mod) systemPrompts() []string {
	prompts := []string{defaultSystemPrompt}
	for _, plugin := range m.settings.Plugins {
		if plugin.Enabled {
			prompts = append(prompts, plugin.Prompts...)
		}
	}
	return prompts
}

func (m *Mod) enabledTools() map[string]tool {
	out := map[string]tool{
		"list": {
			Name:        "list",
			Builtin:     "list",
			Description: "列出可用工具、插件和技能。",
			Schema:      json.RawMessage(`{"type":"object","properties":{"refresh":{"type":"boolean","description":"重新发现本轮的 MCP 工具"}},"additionalProperties":false}`),
		},
		"use": {
			Name:        "use",
			Builtin:     "use",
			Description: "调用工具用 mcp://服务/工具 或 plugin://插件/工具，查询字符串传参。读取技能用 skill://名称。读取文件用 file://文件名/，可加 ?line=1-10 或 ?offset=355-655。HTTP(S) 默认 GET，POST 可传 headers 和 body。",
			Schema:      json.RawMessage(`{"type":"object","properties":{"uri":{"type":"string"},"method":{"type":"string","enum":["GET","POST"]},"headers":{"type":"object","additionalProperties":{"type":"string"}},"body":{"type":"string"}},"required":["uri"]}`),
		},
		"edit": {
			Name:        "edit",
			Builtin:     "edit",
			Description: "按差异修改允许目录内的单个文本文件。每个 oldText 必须在原文件中精确匹配一次，各处修改不能重叠。newText 为空表示删除。创建文件或编辑空文件时，提交一处 oldText 为空的修改。",
			Schema: json.RawMessage(`{
				"type":"object",
				"properties":{
					"path":{"type":"string","minLength":1},
					"changes":{"type":"array","minItems":1,"items":{
						"type":"object",
						"properties":{"oldText":{"type":"string"},"newText":{"type":"string"}},
						"required":["oldText","newText"],
						"additionalProperties":false
					}}
				},
				"required":["path","changes"],
				"additionalProperties":false
			}`),
		},
		"shell": {
			Name:        "shell",
			Builtin:     "shell",
			Description: "在本机执行 Shell 命令。",
			Schema:      json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"},"cwd":{"type":"string"},"timeoutMs":{"type":"integer","minimum":0,"maximum":120000}},"required":["command"]}`),
		},
	}
	if !shellAvailable() {
		delete(out, "shell")
	}
	for _, plugin := range m.settings.Plugins {
		if !plugin.Enabled {
			continue
		}
		for _, entry := range m.pluginDiscoveries[plugin.key()].tools {
			addMCPTool(out, entry)
		}
	}
	return out
}

func addMCPTool(out map[string]tool, entry tool) {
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

func invalidToolNameRune(r rune) bool {
	return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
}
