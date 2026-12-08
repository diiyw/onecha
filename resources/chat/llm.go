package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// attachment is one local image or file added to a message.
type attachment struct {
	Name     string
	MIME     string
	Data     []byte
	Image    bool
	ThumbURL string
}

// message is one conversation turn.
type message struct {
	Role     string
	Resource bool // A local command result in older chat histories.
	Text     string
	Parts    []messagePart
	Files    []attachment
	Error    string
}

type messagePart struct {
	kind     string
	text     string
	tool     toolActivity
	thinking bool
}

const (
	partReasoning = "reasoning"
	partTool      = "tool"
	partText      = "text"
)

func (m message) plainText() string {
	if len(m.Parts) == 0 {
		return m.Text
	}
	var text strings.Builder
	for _, part := range m.Parts {
		if part.kind == partText {
			text.WriteString(part.text)
		}
	}
	text.WriteString(m.Text)
	return text.String()
}

func (m *message) lastPart() *messagePart {
	if len(m.Parts) == 0 {
		return nil
	}
	return &m.Parts[len(m.Parts)-1]
}

type toolActivity struct {
	Name    string      `json:"name"`
	Status  toolStatus  `json:"status"`
	Output  string      `json:"output,omitempty"`
	Caption toolCaption `json:"caption,omitzero"`
}

type toolStatus string

const (
	toolRunning  toolStatus = "running"
	toolWaiting  toolStatus = "waiting"
	toolComplete toolStatus = "complete"
	toolFailed   toolStatus = "failed"
	toolDenied   toolStatus = "denied"
	toolStopped  toolStatus = "stopped"
)

// tool is a native function offered to the model.
type tool struct {
	Server      string
	URL         string
	Name        string
	Description string
	Schema      json.RawMessage
	// Builtin identifies a tool implemented by Onecha itself. MCP tools leave
	// this empty and are dispatched through the MCP client.
	Builtin string
	Plugin  *Plugin
	Command string
}

// llmClient streams responses using the configured provider's chat API.
type llmClient struct {
	http *http.Client
}

func newLLMClient() *llmClient {
	return &llmClient{http: &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return appError("error.apiRedirects")
			}
			first := via[0].URL
			if (req.URL.Host != first.Host || req.URL.Scheme != first.Scheme) &&
				(via[0].Header.Get("Authorization") != "" || via[0].Header.Get("x-api-key") != "" || via[0].Header.Get("x-goog-api-key") != "") {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}}
}

type chatRequest struct {
	Model           string        `json:"model"`
	Messages        []chatMessage `json:"messages"`
	Stream          bool          `json:"stream"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
	Tools           []chatTool    `json:"tools,omitempty"`
	final           bool
}

type chatMessage struct {
	Role       string     `json:"role"`
	Content    any        `json:"content"`
	ToolCalls  []chatCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	toolError  bool
	responses  []json.RawMessage
	claude     []claudeBlock
	gemini     []geminiPart
}

type chatPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *chatImageURL `json:"image_url,omitempty"`
}

type chatImageURL struct {
	URL string `json:"url"`
}

type chatTool struct {
	Type     string       `json:"type"`
	Function chatFunction `json:"function"`
}

type chatFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type chatCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func newChatCall(id, name, arguments string) chatCall {
	call := chatCall{ID: id, Type: "function"}
	call.Function.Name, call.Function.Arguments = name, arguments
	return call
}

type streamDelta struct {
	Content          string `json:"content"`
	ReasoningContent string `json:"reasoning_content"`
	Reasoning        string `json:"reasoning"`
	ToolCalls        []struct {
		Index    int    `json:"index"`
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

type streamChunk struct {
	Choices []struct {
		Delta        streamDelta `json:"delta"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// buildMessages converts the conversation into request messages. Text files are
// inlined; images are sent as data URLs.
func buildMessages(history []message, prompts []string) []chatMessage {
	out := make([]chatMessage, 0, len(history)+len(prompts))
	for _, prompt := range prompts {
		if strings.TrimSpace(prompt) != "" {
			out = append(out, chatMessage{Role: "system", Content: prompt})
		}
	}
	for _, m := range history {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		if m.Resource {
			text := m.plainText()
			// Local command output is user-supplied context. Preserve its provenance
			// when reopening history and when changing model providers.
			if len(out) > 0 && out[len(out)-1].Role == "user" {
				if prompt, ok := out[len(out)-1].Content.(string); ok {
					out[len(out)-1].Content = prompt + "\n\n[指令结果]\n" + text
					continue
				}
			}
			out = append(out, chatMessage{Role: "user", Content: "[指令结果]\n" + text})
		} else {
			out = append(out, encodeMessage(m))
		}
	}
	return out
}

func encodeMessage(m message) chatMessage {
	text := m.plainText()
	if len(m.Files) == 0 {
		return chatMessage{Role: m.Role, Content: text}
	}
	parts := make([]chatPart, 0, len(m.Files)+1)
	if text != "" {
		parts = append(parts, chatPart{Type: "text", Text: text})
	}
	for _, file := range m.Files {
		if file.Image {
			parts = append(parts, chatPart{Type: "image_url", ImageURL: &chatImageURL{
				URL: "data:" + file.MIME + ";base64," + base64.StdEncoding.EncodeToString(file.Data),
			}})
			continue
		}
		parts = append(parts, chatPart{Type: "text", Text: "[" + file.Name + "]\n" + string(file.Data)})
	}
	return chatMessage{Role: m.Role, Content: parts}
}

type inlineImage struct {
	MIME string `json:"mimeType"`
	Data string `json:"data"`
}

func (p chatPart) inlineImage() inlineImage {
	mime, data, _ := strings.Cut(strings.TrimPrefix(p.ImageURL.URL, "data:"), ";base64,")
	return inlineImage{MIME: mime, Data: data}
}

func (p ProviderConfig) apiBase() (*url.URL, error) {
	base, err := url.Parse(p.BaseURL)
	if err != nil || base.Hostname() == "" || (base.Scheme != "https" && base.Scheme != "http") || base.Fragment != "" || base.User != nil {
		return nil, appError("error.apiURL")
	}
	resourcePath := strings.TrimRight(base.Path, "/")
	switch {
	case strings.HasSuffix(resourcePath, "/models"):
		base = base.JoinPath("..")
	case p.Protocol == protocolOpenAI && strings.HasSuffix(resourcePath, "/chat/completions"):
		base = base.JoinPath("..", "..")
	case p.Protocol == protocolOpenAIResponses && strings.HasSuffix(resourcePath, "/responses"),
		p.Protocol == protocolClaude && strings.HasSuffix(resourcePath, "/messages"):
		base = base.JoinPath("..")
	case p.Protocol == protocolGemini && strings.HasSuffix(resourcePath, ":streamGenerateContent") &&
		strings.HasSuffix(path.Dir(resourcePath), "/models"):
		base = base.JoinPath("..", "..")
	case resourcePath == "":
		switch p.Protocol {
		case protocolOpenAIResponses, protocolClaude:
			base = base.JoinPath("v1")
		case protocolGemini:
			base = base.JoinPath("v1beta")
		}
	}
	return base, nil
}

func (p ProviderConfig) endpoint(model string) (*url.URL, error) {
	base, err := p.apiBase()
	if err != nil {
		return nil, err
	}
	switch p.Protocol {
	case protocolOpenAIResponses:
		return base.JoinPath("responses"), nil
	case protocolClaude:
		return base.JoinPath("messages"), nil
	case protocolGemini:
		model = strings.TrimPrefix(model, "models/")
		if model == "" {
			return nil, appError("error.geminiModel")
		}
		endpoint := base.JoinPath("models", url.PathEscape(model)+":streamGenerateContent")
		query := endpoint.Query()
		query.Set("alt", "sse")
		endpoint.RawQuery = query.Encode()
		return endpoint, nil
	default:
		return base.JoinPath("chat", "completions"), nil
	}
}

func (p ProviderConfig) authenticate(request *http.Request, key string) {
	switch p.Protocol {
	case protocolClaude:
		request.Header.Set("anthropic-version", "2023-06-01")
		request.Header.Set("x-api-key", key)
	case protocolGemini:
		request.Header.Set("x-goog-api-key", key)
	default:
		if key != "" {
			request.Header.Set("Authorization", "Bearer "+key)
		}
	}
}

// stream delivers text and reasoning increments and returns the assistant turn
// needed to answer any tool calls.
func (c *llmClient) stream(ctx context.Context, provider ProviderConfig, apiKey string, request chatRequest, onDelta func(text, reasoning string)) (chatMessage, error) {
	endpoint, err := provider.endpoint(request.Model)
	if err != nil {
		return chatMessage{}, err
	}

	request.Stream = true
	var payload any
	switch provider.Protocol {
	case protocolOpenAIResponses:
		payload = makeResponsesRequest(request)
	case protocolClaude:
		payload = makeClaudeRequest(request)
	case protocolGemini:
		payload = makeGeminiRequest(request)
	default:
		if request.final {
			request.Tools = nil
		}
		payload = request
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return chatMessage{}, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return chatMessage{}, err
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "text/event-stream")
	provider.authenticate(httpRequest, apiKey)
	response, err := c.http.Do(httpRequest)
	if err != nil {
		return chatMessage{}, err
	}
	defer response.Body.Close()
	if response.StatusCode/100 != 2 {
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return chatMessage{}, appError("error.apiResponse", response.StatusCode, strings.TrimSpace(string(payload)))
	}
	reader := newSSEReader(response.Body)
	switch provider.Protocol {
	case protocolOpenAIResponses:
		return readResponsesStream(reader, onDelta)
	case protocolClaude:
		return readClaudeStream(reader, onDelta)
	case protocolGemini:
		return readGeminiStream(reader, onDelta)
	default:
		var content strings.Builder
		calls, err := readOpenAIStream(reader, func(text, reasoning string) { content.WriteString(text); onDelta(text, reasoning) })
		return chatMessage{Role: "assistant", Content: content.String(), ToolCalls: calls}, err
	}
}

func readOpenAIStream(reader *sseReader, onDelta func(text, reasoning string)) ([]chatCall, error) {
	var finishReason string
	var calls []chatCall
	var pending []struct {
		id, name, args string
	}
	for {
		data, ok, err := reader.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			if len(pending) > 0 && finishReason == "" {
				return nil, appError("error.toolStreamEnded")
			}
			break
		}
		if data == "[DONE]" {
			break
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil {
			return nil, fmt.Errorf("%s", chunk.Error.Message)
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
			}
			delta := choice.Delta
			if delta.Content != "" || delta.ReasoningContent != "" || delta.Reasoning != "" {
				reasoning := delta.ReasoningContent
				if reasoning == "" {
					reasoning = delta.Reasoning
				}
				onDelta(delta.Content, reasoning)
			}
			for _, call := range delta.ToolCalls {
				if call.Index < 0 || call.Index > 1024 {
					return nil, appError("error.openaiToolIndex", call.Index)
				}
				for len(pending) <= call.Index {
					pending = append(pending, struct{ id, name, args string }{})
				}
				entry := &pending[call.Index]
				if call.ID != "" {
					entry.id = call.ID
				}
				if call.Function.Name != "" {
					entry.name = call.Function.Name
				}
				entry.args += call.Function.Arguments
			}
		}
	}
	for _, entry := range pending {
		if finishReason == "length" || finishReason == "content_filter" || entry.id == "" || entry.name == "" || !json.Valid([]byte(entry.args)) {
			return nil, appError("error.toolIncomplete")
		}
		calls = append(calls, newChatCall(entry.id, entry.name, entry.args))
	}
	return calls, nil
}
