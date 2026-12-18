package chat

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const defaultClaudeOutputLimit = 8192

type claudeRequest struct {
	Model        string            `json:"model"`
	Messages     []claudeMessage   `json:"messages"`
	System       []claudeBlock     `json:"system,omitempty"`
	MaxTokens    int               `json:"max_tokens"`
	Stream       bool              `json:"stream"`
	Tools        []claudeTool      `json:"tools,omitempty"`
	Thinking     map[string]string `json:"thinking,omitempty"`
	OutputConfig map[string]string `json:"output_config,omitempty"`
}

type claudeMessage struct {
	Role    string        `json:"role"`
	Content []claudeBlock `json:"content"`
}

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Thinking  *string         `json:"thinking,omitempty"`
	Signature string          `json:"signature,omitempty"`
	Data      string          `json:"data,omitempty"`
	Source    *claudeImage    `json:"source,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   *string         `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

type claudeImage struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type claudeTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

func claudeSupportsEffort(model string) bool {
	switch model {
	case "claude-sonnet-4-6", "claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8",
		"claude-sonnet-5", "claude-opus-5", "claude-sonnet-5-5", "claude-opus-5-5", "claude-haiku-5-5":
		return true
	}
	return false
}

func makeClaudeRequest(request chatRequest) claudeRequest {
	maxTokens := request.MaxOutputTokens
	if maxTokens <= 0 {
		maxTokens = defaultClaudeOutputLimit
	}
	out := claudeRequest{Model: request.Model, MaxTokens: maxTokens, Stream: request.Stream}
	if claudeSupportsEffort(request.Model) && request.ReasoningEffort != "" {
		effort := request.ReasoningEffort
		if effort == "xhigh" && (request.Model == "claude-sonnet-4-6" || request.Model == "claude-opus-4-6") {
			effort = "high"
		}
		out.Thinking = map[string]string{"type": "adaptive", "display": "summarized"}
		out.OutputConfig = map[string]string{"effort": effort}
	}
	for _, tool := range request.Tools {
		f := tool.Function
		out.Tools = append(out.Tools, claudeTool{Name: f.Name, Description: f.Description, InputSchema: f.Parameters})
	}
	for _, message := range request.Messages {
		role := message.Role
		var blocks []claudeBlock
		switch role {
		case "system":
			out.System = append(out.System, claudeMessageBlocks(message)...)
			continue
		case "tool":
			role = "user"
			content, _ := message.Content.(string)
			blocks = []claudeBlock{{Type: "tool_result", ToolUseID: message.ToolCallID, Content: &content, IsError: message.toolError}}
		default:
			blocks = message.claude
			if len(blocks) == 0 {
				blocks = claudeMessageBlocks(message)
			}
		}
		if len(blocks) == 0 {
			continue
		}
		if last := len(out.Messages) - 1; last >= 0 && out.Messages[last].Role == role {
			out.Messages[last].Content = append(out.Messages[last].Content, blocks...)
		} else {
			out.Messages = append(out.Messages, claudeMessage{Role: role, Content: blocks})
		}
	}
	return out
}

func claudeMessageBlocks(message chatMessage) []claudeBlock {
	switch content := message.Content.(type) {
	case string:
		if strings.TrimSpace(content) != "" {
			return []claudeBlock{{Type: "text", Text: content}}
		}
	case []chatPart:
		blocks := make([]claudeBlock, 0, len(content))
		for _, part := range content {
			if part.ImageURL != nil {
				image := part.inlineImage()
				blocks = append(blocks, claudeBlock{Type: "image", Source: &claudeImage{Type: "base64", MediaType: image.MIME, Data: image.Data}})
			} else if strings.TrimSpace(part.Text) != "" {
				blocks = append(blocks, claudeBlock{Type: "text", Text: part.Text})
			}
		}
		return blocks
	}
	return nil
}

type claudeStreamEvent struct {
	Type    string      `json:"type"`
	Index   int         `json:"index"`
	Block   claudeBlock `json:"content_block"`
	Usage   tokenUsage  `json:"usage"`
	Message struct {
		Usage tokenUsage `json:"usage"`
	} `json:"message"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func readClaudeStream(reader *sseReader, onDelta func(string, string)) (chatMessage, error) {
	type streamedBlock struct {
		block    claudeBlock
		input    strings.Builder
		text     strings.Builder
		thinking strings.Builder
	}
	blocks := make(map[int]*streamedBlock)
	var stopReason string
	var usage tokenUsage
	for {
		data, ok, err := reader.next()
		if err != nil {
			return chatMessage{}, err
		}
		if !ok {
			return chatMessage{}, appError("error.claudeStreamEnded")
		}
		var event claudeStreamEvent
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return chatMessage{}, appError("error.claudeDecode", err)
		}
		if event.Error != nil {
			return chatMessage{}, fmt.Errorf("Claude：%s", event.Error.Message)
		}
		switch event.Type {
		case "message_start":
			usage = event.Message.Usage
		case "content_block_start":
			entry := &streamedBlock{block: event.Block}
			blocks[event.Index] = entry
			entry.text.WriteString(event.Block.Text)
			if event.Block.Thinking != nil {
				entry.thinking.WriteString(*event.Block.Thinking)
			}
			if entry.text.Len() > 0 || entry.thinking.Len() > 0 {
				onDelta(entry.text.String(), entry.thinking.String())
			}
		case "content_block_delta":
			entry := blocks[event.Index]
			if entry == nil {
				return chatMessage{}, appError("error.claudeMissingBlock", event.Index)
			}
			switch event.Delta.Type {
			case "text_delta":
				entry.text.WriteString(event.Delta.Text)
				onDelta(event.Delta.Text, "")
			case "thinking_delta":
				entry.thinking.WriteString(event.Delta.Thinking)
				onDelta("", event.Delta.Thinking)
			case "signature_delta":
				entry.block.Signature += event.Delta.Signature
			case "input_json_delta":
				entry.input.WriteString(event.Delta.PartialJSON)
			}
		case "message_delta":
			usage.Input = max(usage.Input, event.Usage.Input)
			usage.CacheRead = max(usage.CacheRead, event.Usage.CacheRead)
			usage.CacheWrite = max(usage.CacheWrite, event.Usage.CacheWrite)
			usage.Output = max(usage.Output, event.Usage.Output)
			if event.Delta.StopReason != "" {
				stopReason = event.Delta.StopReason
			}
		case "message_stop":
			if stopReason == "refusal" {
				return chatMessage{}, appError("error.claudeRefused")
			}
			answer := chatMessage{Role: "assistant", usageTokens: usage.count()}
			if stopReason == "max_tokens" {
				answer.outputCapped = true
				for _, entry := range blocks {
					if entry.block.Type == "tool_use" {
						answer.toolCallsStarted = true
						break
					}
				}
				return answer, nil
			}
			for _, index := range slices.Sorted(maps.Keys(blocks)) {
				entry := blocks[index]
				block := entry.block
				switch block.Type {
				case "tool_use":
					if entry.input.Len() > 0 {
						block.Input = json.RawMessage(entry.input.String())
					}
					if block.ID == "" || block.Name == "" || !json.Valid(block.Input) {
						return chatMessage{}, appError("error.claudeToolIncomplete")
					}
					answer.ToolCalls = append(answer.ToolCalls, newChatCall(block.ID, block.Name, string(block.Input)))
				case "text":
					block.Text = entry.text.String()
					if strings.TrimSpace(block.Text) == "" {
						continue
					}
				case "thinking":
					thinking := entry.thinking.String()
					block.Thinking = &thinking
				case "redacted_thinking":
				default:
					continue
				}
				answer.claude = append(answer.claude, block)
			}
			return answer, nil
		}
	}
}
