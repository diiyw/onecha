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

	"github.com/diiyw/oneach/resources/chat/host"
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
	m.sendUserMessage(message{Role: "user", Text: prompt, Files: chat.pending}, nil)
}

func (m *Mod) sendUserMessage(user message, edit *messageEditor) {
	channel := m.settings.activeProvider()
	if channel.ID == "" {
		m.showSendError(edit, "chat.providerRequired")
		return
	}
	apiKey := m.secrets[channel.secretID()]
	if apiKey == "" {
		m.loadSecret(channel.secretID())
		m.showSendError(edit, "chat.keyUnavailable")
		return
	}
	user.ImageMode = channel.imageMode()
	if user.ImageMode {
		if key := validateImagePrompt(channel.Model, user); key != "" {
			m.showSendError(edit, key)
			return
		}
	}
	chat := m.active
	if edit != nil {
		if chat.cancel != nil {
			chat.cancel()
			chat.cancel = nil
			chat.approval = nil
			chat.retry = nil
		}
		index := edit.source.index
		clear(chat.Messages[index:])
		chat.Messages = chat.Messages[:index]
		if chat.summary.Through > index {
			chat.summary = contextSummary{}
		}
	} else {
		m.closeMessageEditor()
		chat.pending = nil
		m.renderAttachments()
		m.setPrompt("")
	}
	chat.Messages = append(chat.Messages, user)
	historyEnd := len(chat.Messages) - 1
	if edit != nil {
		m.renderTranscript()
	} else {
		m.appendMessage(user, historyEnd, false)
	}
	m.recordTurn(chat)
	answer := message{Role: "assistant", ImageMode: user.ImageMode}
	if !user.ImageMode {
		answer.Parts = []messagePart{{kind: partReasoning, thinking: true}}
	}
	chat.answer = len(chat.Messages)
	chat.roundStart = 0
	chat.Messages = append(chat.Messages, answer)
	m.answerView = m.appendMessage(answer, chat.answer, true)
	m.scrollTranscript = true
	ctx, cancel := context.WithCancel(context.Background())
	chat.cancel = cancel
	chat.completionID++
	host.SetReplyWorking(true)
	completionID := chat.completionID
	report := func(result workerResult) {
		result.chat = chat
		result.completionID = completionID
		m.submit(result)
	}
	m.updateComposer()
	if user.ImageMode {
		// Retrying a generation after an ambiguous network failure can
		// create and bill for another image.
		go func() {
			files, text, err := m.llm.generateImages(ctx, channel.ProviderConfig, apiKey, user)
			if ctx.Err() != nil {
				report(workerResult{kind: "done", stopped: true})
				return
			}
			report(workerResult{kind: "done", generated: files, text: text, err: err})
		}()
		return
	}
	completion := completionContext{
		system:     buildMessages(nil, m.systemPrompts()),
		history:    buildMessages(chat.Messages[chat.summary.Through:historyEnd], nil),
		current:    []chatMessage{encodeMessage(user)},
		historyEnd: historyEnd,
		checkpoint: chat.summary,
	}
	for i := range completion.history {
		completion.history[i].historyIndex += chat.summary.Through
	}
	r := m.toolRuntime()
	r.approve = func(ctx context.Context, detail string) error { return m.confirmTool(ctx, detail, report) }
	go m.runCompletion(ctx, apiKey, completion, channel.ProviderConfig, channel.Compaction[channel.Model], r, report)
}

func (m *Mod) showSendError(edit *messageEditor, key string) {
	if edit == nil {
		m.appendSystem(m.tr(key))
		return
	}
	edit.errorKey = key
	m.renderMessageEditor(edit)
}

func (m *Mod) runCompletion(ctx context.Context, apiKey string, completion completionContext, provider ProviderConfig, options compactionOptions, r *toolRuntime, report func(workerResult)) {
	defer r.close()
	limits := requestLimits(provider.Model, provider.Protocol)
	completion.onCompaction = func(status compactionStatus) {
		report(workerResult{kind: "compaction", compaction: status})
	}
	delta := func(text, reasoning string) {
		report(workerResult{kind: "delta", text: text, reasoning: reasoning})
	}
	summarize := func(previous string, messages []chatMessage, splitTurn bool) (string, error) {
		return m.llm.summarizeContext(ctx, provider, apiKey, limits, previous, messages, splitTurn)
	}
	request := chatRequest{Model: provider.Model, ReasoningEffort: provider.Effort}
	var err error
	recovered := false
	for ctx.Err() == nil {
		request.Tools = chatTools(r.tools)
		if err = completion.fit(&request, limits, provider.Protocol, options, summarize); err != nil {
			break
		}
		var answer chatMessage
		answer, err = m.streamWithRetries(ctx, provider, apiKey, request, delta, report)
		if !recovered && ctx.Err() == nil && (answer.contextOverflow || earlyLengthStop(answer, request)) {
			_, keepRecent := options.budgets()
			changed, _ := completion.compact(request, limits.Input, keepRecent, completion.inputTokens(request), true, summarize)
			if changed {
				recovered = true
				report(workerResult{kind: "retry-start"})
				continue
			}
		}
		if err != nil || len(answer.ToolCalls) == 0 {
			break
		}
		if answer.usageTokens > 0 {
			completion.usage = &contextUsage{tokens: answer.usageTokens, suffixStart: len(request.Messages) + 1}
		} else {
			completion.usage = nil
		}
		completion.current = append(completion.current, answer)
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
			report(workerResult{kind: "tool-start", activity: activity})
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
			report(workerResult{kind: "tool-done", text: output, toolStatus: status})
			completion.current = append(completion.current, chatMessage{Role: "tool", ToolCallID: call.ID, Name: call.Function.Name, Content: output, toolError: status != toolComplete})
		}
		if ctx.Err() != nil {
			break
		}
		report(workerResult{kind: "round-start"})
	}
	stopped := ctx.Err() != nil
	if stopped {
		err = nil
	}
	report(workerResult{kind: "done", stopped: stopped, err: err, summary: completion.compacted, toolSummary: completion.turnSummary})
}

func earlyLengthStop(answer chatMessage, request chatRequest) bool {
	if !answer.outputCapped || answer.toolCallsStarted || len(answer.ToolCalls) > 0 {
		return false
	}
	text, _ := answer.Content.(string)
	return text == "" || request.MaxOutputTokens > 0 && estimateTextTokens(text) < request.MaxOutputTokens/2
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

const defaultSystemPrompt = `你是 Oneach 的助手。需要读取文件、查询当前信息、核实数据或执行操作时，如果有合适的工具，先调用工具，再根据结果推进任务。若用户要求执行操作，请在授权范围内实际执行。
如果不确定有哪些扩展工具或技能，用 {"command":"extension-tools"} 调用 list 查找，然后选用与任务相关的工具。用户可以从「工作空间」查看你生成的文件。默认用相对路径保存到工作空间，告知用户文件名。文件操作调用 use，schema 填 fs。修改前先用 grep 或 read 定位原文，再用 patch 一次提交涉及的所有文件。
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
			Description: "用 extension-tools 子命令列出 MCP 和插件工具、服务状态及技能。",
			Schema:      json.RawMessage(`{"type":"object","properties":{"command":{"type":"string","enum":["extension-tools"]},"refresh":{"type":"boolean","description":"重新发现本轮的 MCP 工具"}},"required":["command"],"additionalProperties":false}`),
		},
		"use": {
			Name:    "use",
			Builtin: "use",
			Description: `schema 指定协议，host 指定目标，method 指定操作，payload 传参数或原文。
mcp、plugin：host 填 list({"command":"extension-tools"}) 返回的服务名或插件 ID，method 填工具名，payload 按工具定义传 JSON 对象。MCP 也可填已配置的主机、端口和路径，如 127.0.0.1:8080/mcp。只有一个字符串参数时可直接传字符串。
skill：只需 schema 和 host（技能名）。
http、https：host 包含路径，不带协议前缀，如 example.com/api。method 默认 get，payload 对象自动转查询参数。post 将对象作为 JSON、字符串作为原文发送。可传 headers。
fs：host 是文件路径，不做 URL 编码。示例：
{"schema":"fs","host":".","method":"stat"} 查看文件或目录的类型、修改时间和权限，普通文件另含字节数 size 和总行数 totalLines。不列出目录内容。
{"schema":"fs","host":"main.go","method":"read","payload":{"lines":"1,100"}} 从 1 开始，含首尾。省略 payload 读取全文。
{"schema":"fs","host":"main.go","method":"grep","payload":{"keyword":"func"}} 按字面搜索，区分大小写，返回行号和原文。
{"schema":"fs","method":"patch","payload":"diff --git a/empty.txt b/empty.txt\nnew file mode 100644\n"} 一次新建、修改、删除或重命名多个文件。payload 传 UTF-8 Git diff 原文，不做 URL 编码。每个文件以 diff --git a/旧路径 b/新路径 开头，路径相对工作空间。接 --- a/旧路径 和 +++ b/新路径，新建时旧侧、删除时新侧写 /dev/null。重命名用 rename from 旧路径 和 rename to 新路径。每块以 @@ -旧行号,行数 +新行号,行数 @@ 开头，逐行用空格、-、+ 表示上下文、删除、新增。行号、行数及原文须准确。`,
			Schema: json.RawMessage(`{"type":"object","properties":{"schema":{"type":"string","enum":["mcp","plugin","skill","http","https","fs"]},"host":{"type":"string","description":"除 fs patch 外必填"},"method":{"type":"string"},"payload":{"anyOf":[{"type":"object"},{"type":"string"}]},"headers":{"type":"object","additionalProperties":{"type":"string"}}},"required":["schema"],"additionalProperties":false}`),
		},
		"shell": {
			Name:        "shell",
			Builtin:     "shell",
			Description: "在本机执行 Shell 命令，默认在工作空间运行，cwd 相对于工作空间或为绝对路径。",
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
