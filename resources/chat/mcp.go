package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// mcpClient speaks the MCP Streamable HTTP transport. Mobile platforms cannot
// spawn stdio servers, so only the HTTP transport is supported.
type mcpClient struct {
	http     *http.Client
	session  string
	sequence int
}

func newMCPClient() *mcpClient {
	return &mcpClient{http: &http.Client{Timeout: 60 * time.Second}}
}

type mcpRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type mcpResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type mcpToolList struct {
	Tools []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"inputSchema"`
	} `json:"tools"`
}

func (c *mcpClient) call(ctx context.Context, url, method string, params any) (json.RawMessage, error) {
	c.sequence++
	body, err := json.Marshal(mcpRequest{JSONRPC: "2.0", ID: c.sequence, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		request.Header.Set("Mcp-Session-Id", c.session)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if session := response.Header.Get("Mcp-Session-Id"); session != "" {
		c.session = session
	}
	if response.StatusCode/100 != 2 {
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		return nil, fmt.Errorf("MCP %s 返回 %d：%s", method, response.StatusCode, strings.TrimSpace(string(payload)))
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	data := payload
	if strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		reader := newSSEReader(bytes.NewReader(payload))
		data = nil
		for {
			chunk, ok, err := reader.next()
			if err != nil {
				return nil, err
			}
			if !ok {
				break
			}
			if chunk != "" && chunk != "[DONE]" {
				data = []byte(chunk)
				break
			}
		}
		if data == nil {
			return nil, fmt.Errorf("MCP %s 未返回结果", method)
		}
	}
	var decoded mcpResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("MCP %s 响应无法解析：%w", method, err)
	}
	if decoded.Error != nil {
		return nil, fmt.Errorf("MCP %s 失败：%s", method, decoded.Error.Message)
	}
	return decoded.Result, nil
}

func (c *mcpClient) initialize(ctx context.Context, url string) error {
	if _, err := c.call(ctx, url, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "Onecha", "version": "1.0"},
	}); err != nil {
		return err
	}
	c.sequence++
	notification, _ := json.Marshal(mcpRequest{JSONRPC: "2.0", Method: "notifications/initialized"})
	if request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(notification)); err == nil {
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		if c.session != "" {
			request.Header.Set("Mcp-Session-Id", c.session)
		}
		if response, err := c.http.Do(request); err == nil {
			response.Body.Close()
		}
	}
	return ctx.Err()
}

func (c *mcpClient) listTools(ctx context.Context, url string) ([]tool, error) {
	if err := c.initialize(ctx, url); err != nil {
		return nil, err
	}
	result, err := c.call(ctx, url, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var list mcpToolList
	if err := json.Unmarshal(result, &list); err != nil {
		return nil, err
	}
	tools := make([]tool, 0, len(list.Tools))
	for _, entry := range list.Tools {
		tools = append(tools, tool{Name: entry.Name, Description: entry.Description, Schema: entry.InputSchema})
	}
	return tools, nil
}

// callMCPTool shares a single initialized session per endpoint for a chat turn.
func callMCPTool(ctx context.Context, clients map[string]*mcpClient, entry tool, arguments json.RawMessage) (string, error) {
	client := clients[entry.URL]
	if client == nil {
		client = newMCPClient()
		if err := client.initialize(ctx, entry.URL); err != nil {
			return "", err
		}
		clients[entry.URL] = client
	}
	return client.callTool(ctx, entry.URL, entry.Name, arguments)
}

// callTool invokes one tool and returns its textual result.
func (c *mcpClient) callTool(ctx context.Context, url, name string, arguments json.RawMessage) (string, error) {
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	result, err := c.call(ctx, url, "tools/call", map[string]any{"name": name, "arguments": arguments})
	if err != nil {
		return "", err
	}
	var content struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(result, &content); err != nil {
		return string(result), nil
	}
	var text strings.Builder
	for _, part := range content.Content {
		if part.Text != "" {
			if text.Len() > 0 {
				text.WriteString("\n")
			}
			text.WriteString(part.Text)
		}
	}
	if content.IsError {
		return text.String(), fmt.Errorf("工具 %s 报告错误", name)
	}
	if text.Len() == 0 {
		return string(result), nil
	}
	return text.String(), nil
}
