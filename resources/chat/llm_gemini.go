package chat

import (
	"encoding/json"
	"fmt"
	"strings"
)

type geminiRequest struct {
	Contents          []geminiContent `json:"contents"`
	SystemInstruction *geminiContent  `json:"systemInstruction,omitempty"`
	Tools             []geminiTool    `json:"tools,omitempty"`
	GenerationConfig  map[string]any  `json:"generationConfig,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text             *string                 `json:"text,omitempty"`
	InlineData       *inlineImage            `json:"inlineData,omitempty"`
	Thought          bool                    `json:"thought,omitempty"`
	ThoughtSignature string                  `json:"thoughtSignature,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiFunctionCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type geminiFunctionResponse struct {
	ID       string            `json:"id,omitempty"`
	Name     string            `json:"name"`
	Response map[string]string `json:"response"`
}

type geminiTool struct {
	Declarations []geminiFunction `json:"functionDeclarations"`
}

type geminiFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parametersJsonSchema,omitempty"`
}

func geminiThinkingLevel(model, effort string) string {
	model = strings.TrimPrefix(model, "models/")
	switch model {
	case "gemini-3.6-flash", "gemini-3.5-flash-lite", "gemini-3.1-flash-lite", "gemini-3-flash-preview":
	case "gemini-4-carbon", "gemini-4-argon", "gemini-4-hydrogen", "gemini-4-neon", "gemini-3.8-flash", "gemini-3.1-pro-preview":
		if effort == "minimal" {
			effort = "low"
		}
	case "gemini-3-pro-preview":
		switch effort {
		case "minimal":
			effort = "low"
		case "medium":
			effort = "high"
		}
	default:
		return ""
	}
	return strings.ToUpper(effort)
}

func makeGeminiRequest(request chatRequest) geminiRequest {
	var out geminiRequest
	if request.MaxOutputTokens > 0 {
		out.GenerationConfig = map[string]any{"maxOutputTokens": request.MaxOutputTokens}
	}
	if level := geminiThinkingLevel(request.Model, request.ReasoningEffort); level != "" {
		if out.GenerationConfig == nil {
			out.GenerationConfig = make(map[string]any)
		}
		out.GenerationConfig["thinkingConfig"] = map[string]any{"thinkingLevel": level, "includeThoughts": true}
	}
	if len(request.Tools) > 0 {
		var tools geminiTool
		for _, tool := range request.Tools {
			f := tool.Function
			tools.Declarations = append(tools.Declarations, geminiFunction{Name: f.Name, Description: f.Description, Parameters: f.Parameters})
		}
		out.Tools = []geminiTool{tools}
	}
	for _, message := range request.Messages {
		role := message.Role
		var parts []geminiPart
		switch role {
		case "system":
			if parts := geminiMessageParts(message); len(parts) > 0 {
				if out.SystemInstruction == nil {
					out.SystemInstruction = &geminiContent{}
				}
				out.SystemInstruction.Parts = append(out.SystemInstruction.Parts, parts...)
			}
			continue
		case "assistant":
			role = "model"
			parts = message.gemini
			if len(parts) == 0 {
				parts = geminiMessageParts(message)
			}
		case "tool":
			role = "user"
			output, _ := message.Content.(string)
			key := "output"
			if message.toolError {
				key = "error"
			}
			response := geminiFunctionResponse{ID: message.ToolCallID, Name: message.Name, Response: map[string]string{key: output}}
			parts = []geminiPart{{FunctionResponse: &response}}
		default:
			parts = geminiMessageParts(message)
		}
		if len(parts) == 0 {
			continue
		}
		if last := len(out.Contents) - 1; last >= 0 && out.Contents[last].Role == role {
			out.Contents[last].Parts = append(out.Contents[last].Parts, parts...)
		} else {
			out.Contents = append(out.Contents, geminiContent{Role: role, Parts: parts})
		}
	}
	return out
}

func geminiMessageParts(message chatMessage) []geminiPart {
	switch content := message.Content.(type) {
	case string:
		if strings.TrimSpace(content) != "" {
			return []geminiPart{{Text: &content}}
		}
	case []chatPart:
		parts := make([]geminiPart, 0, len(content))
		for _, part := range content {
			if part.ImageURL != nil {
				image := part.inlineImage()
				parts = append(parts, geminiPart{InlineData: &image})
			} else if strings.TrimSpace(part.Text) != "" {
				parts = append(parts, geminiPart{Text: &part.Text})
			}
		}
		return parts
	}
	return nil
}

type geminiStreamChunk struct {
	Usage struct {
		Input    int `json:"promptTokenCount"`
		Output   int `json:"candidatesTokenCount"`
		Thoughts int `json:"thoughtsTokenCount"`
		Total    int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
	Candidates []struct {
		Index        int           `json:"index"`
		Content      geminiContent `json:"content"`
		FinishReason string        `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason        string `json:"blockReason"`
		BlockReasonMessage string `json:"blockReasonMessage"`
	} `json:"promptFeedback"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func readGeminiStream(reader *sseReader, onDelta func(string, string)) (chatMessage, error) {
	answer := chatMessage{Role: "assistant"}
	for {
		data, ok, err := reader.next()
		if err != nil {
			return chatMessage{}, err
		}
		if !ok {
			return chatMessage{}, appError("error.geminiStreamEnded")
		}
		var chunk geminiStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return chatMessage{}, appError("error.geminiDecode", err)
		}
		if tokens := (tokenUsage{Input: chunk.Usage.Input, Output: chunk.Usage.Output + chunk.Usage.Thoughts, Total: chunk.Usage.Total}).count(); tokens > 0 {
			answer.usageTokens = tokens
		}
		if chunk.Error != nil {
			return chatMessage{}, fmt.Errorf("Gemini：%s", chunk.Error.Message)
		}
		if reason := chunk.PromptFeedback.BlockReason; reason != "" && reason != "BLOCK_REASON_UNSPECIFIED" {
			return chatMessage{}, appError("error.geminiRefused", reason, chunk.PromptFeedback.BlockReasonMessage)
		}
		for _, candidate := range chunk.Candidates {
			if candidate.Index != 0 {
				continue
			}
			for _, part := range candidate.Content.Parts {
				if part.Text != nil && *part.Text != "" {
					if part.Thought {
						onDelta("", *part.Text)
					} else {
						onDelta(*part.Text, "")
					}
				}
				if call := part.FunctionCall; call != nil {
					if call.Name == "" {
						return chatMessage{}, appError("error.geminiToolName")
					}
					arguments := "{}"
					if len(call.Args) > 0 {
						arguments = string(call.Args)
					}
					answer.ToolCalls = append(answer.ToolCalls, newChatCall(call.ID, call.Name, arguments))
				}
				if part.ThoughtSignature != "" || part.FunctionCall != nil || part.InlineData != nil || part.Text != nil && *part.Text != "" {
					answer.gemini = append(answer.gemini, part)
				}
			}
			switch candidate.FinishReason {
			case "", "FINISH_REASON_UNSPECIFIED":
			case "STOP":
				return answer, nil
			case "MAX_TOKENS":
				answer.toolCallsStarted = len(answer.ToolCalls) > 0
				answer.ToolCalls = nil
				answer.outputCapped = true
				return answer, nil
			default:
				return chatMessage{}, appError("error.geminiStopped", candidate.FinishReason)
			}
		}
	}
}
