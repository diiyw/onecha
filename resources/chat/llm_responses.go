package chat

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

type responsesRequest struct {
	Model           string            `json:"model"`
	Input           []any             `json:"input"`
	Stream          bool              `json:"stream"`
	Store           bool              `json:"store"`
	Reasoning       map[string]string `json:"reasoning,omitempty"`
	Tools           []responsesTool   `json:"tools,omitempty"`
	MaxOutputTokens int               `json:"max_output_tokens,omitempty"`
}

type responsesTool struct {
	Type string `json:"type"`
	chatFunction
	Strict bool `json:"strict"`
}

type responsesMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type responsesPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type responsesToolOutput struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
	Output string `json:"output"`
}

func responsesEffort(model, effort string) string {
	switch model {
	case "gpt-5", "gpt-5-mini", "gpt-5-nano":
		return effort
	case "gpt-5.1", "gpt-5.2", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.5",
		"gpt-6.2-sol", "gpt-6.2-astra", "o1", "o3", "o3-mini", "o4-mini":
		if effort == "minimal" {
			return "low"
		}
		return effort
	default:
		return ""
	}
}

func makeResponsesRequest(request chatRequest) responsesRequest {
	out := responsesRequest{
		Model:           request.Model,
		Input:           make([]any, 0, len(request.Messages)),
		Stream:          request.Stream,
		MaxOutputTokens: request.MaxOutputTokens,
	}
	if effort := responsesEffort(request.Model, request.ReasoningEffort); effort != "" {
		out.Reasoning = map[string]string{"effort": effort}
	}
	for _, tool := range request.Tools {
		out.Tools = append(out.Tools, responsesTool{Type: "function", chatFunction: tool.Function})
	}
	for _, message := range request.Messages {
		if len(message.responses) > 0 {
			// Replay the output in order, including encrypted reasoning, with store=false.
			for _, item := range message.responses {
				out.Input = append(out.Input, item)
			}
			continue
		}
		if message.Role == "tool" {
			output, _ := message.Content.(string)
			out.Input = append(out.Input, responsesToolOutput{Type: "function_call_output", CallID: message.ToolCallID, Output: output})
			continue
		}
		switch content := message.Content.(type) {
		case string:
			if strings.TrimSpace(content) != "" {
				out.Input = append(out.Input, responsesMessage{Role: message.Role, Content: content})
			}
		case []chatPart:
			parts := make([]responsesPart, 0, len(content))
			for _, part := range content {
				if part.ImageURL != nil {
					parts = append(parts, responsesPart{Type: "input_image", ImageURL: part.ImageURL.URL, Detail: "auto"})
				} else if part.Text != "" {
					parts = append(parts, responsesPart{Type: "input_text", Text: part.Text})
				}
			}
			if len(parts) > 0 {
				out.Input = append(out.Input, responsesMessage{Role: message.Role, Content: parts})
			}
		}
	}
	return out
}

type responsesEvent struct {
	Type        string          `json:"type"`
	Delta       string          `json:"delta"`
	OutputIndex int             `json:"output_index"`
	Item        json.RawMessage `json:"item"`
	Message     string          `json:"message"`
	Response    struct {
		Usage  tokenUsage        `json:"usage"`
		Output []json.RawMessage `json:"output"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
	} `json:"response"`
}

func readResponsesStream(reader *sseReader, onDelta func(string, string)) (chatMessage, error) {
	items := make(map[int]json.RawMessage)
	var toolCallsStarted bool
	for {
		data, ok, err := reader.next()
		if err != nil {
			return chatMessage{}, err
		}
		if !ok || data == "[DONE]" {
			return chatMessage{}, appError("error.responsesStreamEnded")
		}
		var event responsesEvent
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return chatMessage{}, appError("error.responsesDecode", err)
		}
		switch event.Type {
		case "response.function_call_arguments.delta", "response.function_call_arguments.done":
			toolCallsStarted = true
		case "response.output_text.delta", "response.refusal.delta":
			onDelta(event.Delta, "")
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			onDelta("", event.Delta)
		case "response.output_item.done":
			items[event.OutputIndex] = event.Item
		case "response.completed":
			output := event.Response.Output
			if len(output) == 0 {
				for _, index := range slices.Sorted(maps.Keys(items)) {
					output = append(output, items[index])
				}
			}
			answer, err := responsesAssistantMessage(output)
			answer.usageTokens = event.Response.Usage.count()
			return answer, err
		case "error", "response.failed":
			message := event.Message
			if event.Response.Error != nil && event.Response.Error.Message != "" {
				message = event.Response.Error.Message
			}
			if message == "" {
				return chatMessage{}, appError("error.responsesFailed")
			}
			return chatMessage{}, appError("error.responsesFailureDetail", message)
		case "response.incomplete":
			if details := event.Response.IncompleteDetails; details != nil && details.Reason != "" {
				return chatMessage{outputCapped: details.Reason == "max_output_tokens", toolCallsStarted: toolCallsStarted}, appError("error.responsesIncompleteReason", details.Reason)
			}
			return chatMessage{}, appError("error.responsesIncomplete")
		}
	}
}

func responsesAssistantMessage(output []json.RawMessage) (chatMessage, error) {
	answer := chatMessage{Role: "assistant"}
	for _, raw := range output {
		var item struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Status    string `json:"status"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return chatMessage{}, appError("error.responsesOutput", err)
		}
		if item.Type == "function_call" {
			if item.CallID == "" || item.Name == "" || !json.Valid([]byte(item.Arguments)) || (item.Status != "" && item.Status != "completed") {
				return chatMessage{}, appError("error.responsesToolIncomplete")
			}
			answer.ToolCalls = append(answer.ToolCalls, newChatCall(item.CallID, item.Name, item.Arguments))
		}
		answer.responses = append(answer.responses, raw)
	}
	return answer, nil
}
