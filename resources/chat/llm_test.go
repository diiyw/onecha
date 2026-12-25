package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestListProviderModels(t *testing.T) {
	tests := []struct {
		protocol providerProtocol
		basePath string
		auth     string
		key      string
		requests []string
		pages    []string
		want     []string
	}{
		{protocolOpenAI, "/proxy/chat/completions", "Authorization", "Bearer token",
			[]string{"/proxy/models"},
			[]string{`{"data":[{"id":"first"},{"id":"first"},{"id":"second"}]}`},
			[]string{"first", "second"}},
		{protocolOpenAIResponses, "/proxy/responses?tenant=test", "Authorization", "Bearer token",
			[]string{"/proxy/models?tenant=test"},
			[]string{`{"data":[{"id":"first"}]}`},
			[]string{"first"}},
		{protocolClaude, "", "x-api-key", "token",
			[]string{"/v1/models", "/v1/models?after_id=first"},
			[]string{`{"data":[{"id":"first"}],"has_more":true,"last_id":"first"}`, `{"data":[{"id":"second"}]}`},
			[]string{"first", "second"}},
		{protocolGemini, "/proxy/models/old:streamGenerateContent?alt=sse", "x-goog-api-key", "token",
			[]string{"/proxy/models", "/proxy/models?pageToken=page2"},
			[]string{
				`{"models":[{"name":"models/embedding","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"page2"}`,
				`{"models":[{"name":"models/chat","supportedGenerationMethods":["generateContent"]}]}`,
			},
			[]string{"chat"}},
	}
	for _, tc := range tests {
		t.Run(string(tc.protocol), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.Header.Get(tc.auth) != tc.key {
					t.Error("incorrect model request method or authentication")
				}
				if tc.protocol == protocolClaude && r.Header.Get("anthropic-version") == "" {
					t.Error("missing API version")
				}
				i := slices.Index(tc.requests, r.URL.RequestURI())
				if i == -1 {
					t.Errorf("unexpected URL %s", r.URL)
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, tc.pages[i])
			}))
			defer server.Close()
			provider := ProviderConfig{Protocol: tc.protocol, BaseURL: server.URL + tc.basePath}
			got, err := newLLMClient().listModels(t.Context(), provider, "token")
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("models = %v, err = %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestExtraHighEffortRequests(t *testing.T) {
	for _, tc := range []struct {
		protocol providerProtocol
		model    string
		want     string
	}{
		{protocolOpenAI, "my-model", `"reasoning_effort":"xhigh"`},
		{protocolOpenAI, "o4-mini", `"reasoning_effort":"high"`},
		{protocolOpenAIResponses, "gpt-5.2", `"reasoning":{"effort":"xhigh"}`},
		{protocolOpenAIResponses, "gpt-5-mini", `"reasoning":{"effort":"high"}`},
		{protocolClaude, "claude-opus-4-7", `"output_config":{"effort":"xhigh"}`},
		{protocolClaude, "claude-sonnet-4-6", `"output_config":{"effort":"high"}`},
		{protocolGemini, "models/gemini-4-hydrogen", `"thinkingLevel":"XHIGH"`},
		{protocolGemini, "gemini-3.6-flash", `"thinkingLevel":"HIGH"`},
		{protocolGemini, "gemini-3-pro-preview", `"thinkingLevel":"HIGH"`},
	} {
		t.Run(string(tc.protocol)+"/"+tc.model, func(t *testing.T) {
			var body strings.Builder
			client := &llmClient{http: &http.Client{Transport: retryTransport(func(r *http.Request) (*http.Response, error) {
				if _, err := io.Copy(&body, r.Body); err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
			})}}
			p := ProviderConfig{Protocol: tc.protocol, BaseURL: "https://model.test", Model: tc.model}
			req := chatRequest{Model: tc.model, ReasoningEffort: "xhigh"}
			client.stream(t.Context(), p, "token", req, func(string, string) {})
			if !strings.Contains(body.String(), tc.want) {
				t.Errorf("expected %s in %s", tc.want, body.String())
			}
		})
	}
}

func TestProviderToolRoundTrip(t *testing.T) {
	const toolName = "weather__lookup"
	tests := []struct {
		protocol providerProtocol
		model    string
		target   string
		auth     string
		first    []string
		final    []string
		initial  []string
		followup []string
	}{
		{
			protocol: protocolOpenAI, model: "my-model", target: "/proxy/chat/completions", auth: "Authorization",
			first: []string{
				`{"choices":[{"delta":{"reasoning_content":"thinking","content":"Checking. ","tool_calls":[{"index":0,"id":"call_1","function":{"name":"weather__lookup","arguments":"{\"city\":"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Beijing\"}"}}]}}]}`,
				`[DONE]`,
			},
			final:    []string{`{"choices":[{"delta":{"content":"Sunny."}}]}`, `[DONE]`},
			initial:  []string{`"model":"my-model"`, `"stream":true`, `"reasoning_effort":"medium"`, `"role":"system"`, `"image_url":{"url":"data:image/png;base64,AQID"}`, `"parameters":{"type":"object"}`},
			followup: []string{`"tool_calls":[{"id":"call_1"`, `"role":"tool","content":"sunny","tool_call_id":"call_1"`},
		},
		{
			protocol: protocolOpenAIResponses, model: "gpt-5-mini", target: "/proxy/responses?tenant=test", auth: "Authorization",
			first: []string{
				`{"type":"response.reasoning_summary_text.delta","delta":"thinking"}`,
				`{"type":"response.output_text.delta","delta":"Checking. "}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"opaque-state"}}`,
				`{"type":"response.output_item.done","output_index":1,"item":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Checking. ","annotations":[]}]}}`,
				`{"type":"response.function_call_arguments.delta","output_index":2,"item_id":"fc_1","delta":"{\"city\":"}`,
				`{"type":"response.function_call_arguments.delta","output_index":2,"item_id":"fc_1","delta":"\"Beijing\"}"}`,
				`{"type":"response.output_item.done","output_index":2,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"weather__lookup","arguments":"{\"city\":\"Beijing\"}","status":"completed"}}`,
				`{"type":"response.completed","response":{"status":"completed"}}`,
			},
			final: []string{`{"type":"response.output_text.delta","delta":"Sunny."}`, `{"type":"response.completed","response":{"status":"completed"}}`},
			initial: []string{
				`"model":"gpt-5-mini"`, `"input":[{"role":"system","content":"Give a short answer."}`, `"stream":true`, `"store":false`, `"max_output_tokens":128000`,
				`"type":"input_image","image_url":"data:image/png;base64,AQID","detail":"auto"`, `"reasoning":{"effort":"medium"}`,
				`"tools":[{"type":"function","name":"weather__lookup","description":"Look up weather","parameters":{"type":"object"},"strict":false}]`,
			},
			followup: []string{
				`"encrypted_content":"opaque-state"`, `"type":"output_text","text":"Checking. "`,
				`"type":"function_call","id":"fc_1","call_id":"call_1"`, `"type":"function_call_output","call_id":"call_1","output":"sunny"`,
			},
		},
		{
			protocol: protocolClaude, model: "claude-sonnet-4-6", target: "/proxy/messages", auth: "x-api-key",
			first: []string{
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"thinking"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signature"}}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Checking. "}}`,
				`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"call_1","name":"weather__lookup","input":{}}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"Beijing\"}"}}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
				`{"type":"message_stop"}`,
			},
			final:    []string{`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Sunny."}}`, `{"type":"message_stop"}`},
			initial:  []string{`"model":"claude-sonnet-4-6"`, `"stream":true`, `"max_tokens":128000`, `"output_config":{"effort":"medium"}`, `"system":[{"type":"text","text":"Give a short answer."}]`, `"type":"image","source":{"type":"base64","media_type":"image/png","data":"AQID"}`, `"input_schema":{"type":"object"}`},
			followup: []string{`"type":"thinking","thinking":"thinking","signature":"signature"`, `"type":"text","text":"Checking. "`, `"type":"tool_use","id":"call_1","name":"weather__lookup","input":{"city":"Beijing"}`, `"type":"tool_result","tool_use_id":"call_1","content":"sunny"`},
		},
		{
			protocol: protocolGemini, model: "models/gemini-3.6-flash", target: "/proxy/models/gemini-3.6-flash:streamGenerateContent?alt=sse", auth: "x-goog-api-key",
			first: []string{
				`{"candidates":[{"content":{"parts":[{"text":"thinking","thought":true}]}}]}`,
				`{"candidates":[{"content":{"parts":[{"text":"Checking. "},{"text":"","thoughtSignature":"text-signature"},{"thoughtSignature":"call-signature","functionCall":{"id":"call_1","name":"weather__lookup","args":{"city":"Beijing"}}}]},"finishReason":"STOP"}]}`,
			},
			final:    []string{`{"candidates":[{"content":{"parts":[{"text":"Sunny."}]},"finishReason":"STOP"}]}`},
			initial:  []string{`"systemInstruction":{"parts":[{"text":"Give a short answer."}]}`, `"thinkingLevel":"MEDIUM"`, `"maxOutputTokens":65536`, `"role":"user"`, `"inlineData":{"mimeType":"image/png","data":"AQID"}`, `"parametersJsonSchema":{"type":"object"}`},
			followup: []string{`"role":"model"`, `"text":"","thoughtSignature":"text-signature"`, `"thoughtSignature":"call-signature","functionCall":{"id":"call_1","name":"weather__lookup","args":{"city":"Beijing"}}`, `"functionResponse":{"id":"call_1","name":"weather__lookup","response":{"output":"sunny"}}`},
		},
	}
	for _, tc := range tests {
		t.Run(string(tc.protocol), func(t *testing.T) {
			type request struct {
				target string
				header http.Header
				body   string
			}
			requests := make(chan request, 3)
			mcpRequests := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.URL.Path == "/mcp" {
					w.Header().Set("Content-Type", "application/json")
					if r.Method == http.MethodDelete {
						w.WriteHeader(http.StatusNoContent)
						return
					}
					var rpc struct{ ID json.RawMessage }
					json.Unmarshal(body, &rpc)
					if strings.Contains(string(body), `"method":"server/discover"`) {
						fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"unknown method"}}`, rpc.ID)
						return
					}
					if strings.Contains(string(body), `"method":"initialize"`) {
						w.Header().Set("Mcp-Session-Id", "test-session")
						fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"weather","version":"1"},"capabilities":{"tools":{}}}}`, rpc.ID)
						return
					}
					if r.Header.Get("Mcp-Session-Id") != "test-session" {
						t.Error("missing MCP session ID")
					}
					if strings.Contains(string(body), `"method":"notifications/initialized"`) {
						w.WriteHeader(http.StatusAccepted)
						return
					}
					mcpRequests <- string(body)
					fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"sunny"}]}}`, rpc.ID)
					return
				}
				events := tc.first
				if len(requests) > 0 {
					events = tc.final
				}
				requests <- request{target: r.URL.RequestURI(), header: r.Header.Clone(), body: string(body)}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range events {
					fmt.Fprintf(w, "data: %s\r\n\r\n", event)
				}
			}))
			defer server.Close()

			provider := ProviderConfig{Protocol: tc.protocol, BaseURL: server.URL + "/proxy/", Model: tc.model, Effort: "medium"}
			if tc.protocol == protocolOpenAIResponses {
				provider.BaseURL += "responses/?tenant=test"
			}
			messages := buildMessages([]message{{Role: "user", Text: "Here is a photo.", Files: []attachment{
				{MIME: "image/png", Image: true, Data: []byte{1, 2, 3}}, {Name: "note.txt", Data: []byte("a note")},
			}}}, []string{"Give a short answer."})
			tools := map[string]tool{toolName: {Server: "weather", URL: server.URL + "/mcp", Name: "lookup", Description: "Look up weather", Schema: json.RawMessage(`{"type":"object"}`)}}
			mod := Mod{llm: newLLMClient(), results: make(chan workerResult, 16), closed: make(chan struct{})}
			completion := completionContext{system: messages[:1], current: messages[1:]}
			mod.runCompletion(context.Background(), "test-key", completion, provider, compactionOptions{}, &toolRuntime{tools: tools, clients: map[string]*mcpClient{}}, mod.submit)
			close(mod.results)
			var response, reasoning string
			for result := range mod.results {
				if result.err != nil {
					t.Fatal(result.err)
				}
				if result.kind == "delta" {
					response += result.text
					reasoning += result.reasoning
				}
			}
			if response != "Checking. Sunny." || reasoning != "thinking" || len(requests) != 2 || len(mcpRequests) != 1 {
				t.Fatalf("unexpected round trip: response=%q reasoning=%q model requests=%d MCP requests=%d", response, reasoning, len(requests), len(mcpRequests))
			}
			if body := <-mcpRequests; !strings.Contains(body, `"arguments":{"city":"Beijing"}`) || !strings.Contains(body, `"name":"lookup"`) {
				t.Fatalf("unexpected MCP request %s", body)
			}
			for _, expectedParts := range [][]string{append(tc.initial, `[note.txt]\na note`), tc.followup} {
				req := <-requests
				key := "test-key"
				if tc.auth == "Authorization" {
					key = "Bearer " + key
				}
				if req.target != tc.target || req.header.Get(tc.auth) != key || req.header.Get("Accept") != "text/event-stream" {
					t.Errorf("unexpected request target or headers: %s %v", req.target, req.header)
				}
				if tc.protocol == protocolClaude && req.header.Get("anthropic-version") != "2023-06-01" {
					t.Errorf("missing Anthropic version: %v", req.header)
				}
				for _, expected := range expectedParts {
					if !strings.Contains(req.body, expected) {
						t.Errorf("request missing %s in %s", expected, req.body)
					}
				}
			}
		})
	}
}

func TestCompletionBeyondFormerToolLimits(t *testing.T) {
	const toolRounds = 9
	const batchSize = 1026
	skill := strings.Repeat("x", 129<<10) + "\nEnd of skill."
	requests := 0
	client := &llmClient{http: &http.Client{Transport: retryTransport(func(req *http.Request) (*http.Response, error) {
		var request chatRequest
		if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		round := requests
		requests++
		if len(request.Tools) == 0 {
			t.Fatalf("request %d did not advertise tools", requests)
		}
		if round == 1 && (len(request.Messages) != 2 || request.Messages[1].Content != skill) {
			t.Fatal("large tool result was not forwarded in full")
		}
		if round == 2 {
			if len(request.Messages) != batchSize+3 {
				t.Fatalf("received %d messages after %d tool calls", len(request.Messages), batchSize)
			}
			results := request.Messages[len(request.Messages)-batchSize:]
			for index, result := range results {
				if result.Role != "tool" || result.ToolCallID != fmt.Sprintf("call_1_%d", index) {
					t.Fatalf("unexpected tool result at index %d: %s %s", index, result.Role, result.ToolCallID)
				}
			}
		}

		var stream strings.Builder
		if round == toolRounds {
			stream.WriteString(`data: {"choices":[{"delta":{"content":"finished"}}]}` + "\n\n")
		} else {
			name, args, count := "list", `{"command":"extension-tools"}`, 1
			switch round {
			case 0:
				name, args = "use", `{"uri":"skill://testing"}`
			case 1:
				count = batchSize
			}
			for index := count - 1; index >= 0; index-- {
				fmt.Fprintf(&stream, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":%d,\"id\":\"call_%d_%d\",\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n", index, round, index, name, args)
			}
		}
		stream.WriteString("data: [DONE]\n\n")
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(stream.String()))}, nil
	})}}
	mod := Mod{
		llm:      client,
		results:  make(chan workerResult, 3*(batchSize+toolRounds)),
		settings: Settings{Plugins: []Plugin{{Enabled: true, Skills: map[string]string{"testing": skill}}}},
	}
	provider := ProviderConfig{BaseURL: "https://model.test", Protocol: protocolOpenAI, Model: "model"}
	mod.runCompletion(t.Context(), "test-key", completionContext{}, provider, compactionOptions{}, mod.toolRuntime(), mod.submit)
	close(mod.results)

	var reply string
	var completedCalls int
	for result := range mod.results {
		if result.err != nil || result.stopped {
			t.Fatalf("completion stopped: %v", result.err)
		}
		if result.kind == "tool-done" && result.toolStatus == toolComplete {
			completedCalls++
		}
		if result.kind == "delta" {
			reply += result.text
		}
	}
	if requests != toolRounds+1 || completedCalls != batchSize+toolRounds-1 || reply != "finished" {
		t.Fatalf("requests=%d, completed tools=%d, reply=%q", requests, completedCalls, reply)
	}
}

func TestResponsesTerminalEvents(t *testing.T) {
	const call = `{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}"}`
	for _, tc := range []struct {
		terminal string
		wantErr  string
	}{
		{terminal: `{"type":"response.completed","response":{"output":[` + call + `]}}`},
		{terminal: `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`, wantErr: "max_output_tokens"},
		{terminal: `{"type":"response.failed","response":{"error":{"message":"server failure"}}}`, wantErr: "server failure"},
		{terminal: `{"type":"error","message":"stream error"}`, wantErr: "stream error"},
		{terminal: "[DONE]", wantErr: "提前结束"},
	} {
		stream := `data: {"type":"response.output_item.done","output_index":0,"item":` + call + "}\n\n" + "data: " + tc.terminal + "\n\n"
		answer, err := readResponsesStream(newSSEReader(strings.NewReader(stream)), func(string, string) {})
		if tc.wantErr == "" {
			if err != nil || len(answer.ToolCalls) != 1 || answer.ToolCalls[0].ID != "call_1" {
				t.Fatalf("completed response returned %+v, %v", answer, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) || len(answer.ToolCalls) != 0 {
			t.Fatalf("terminal event %s returned %+v, %v", tc.terminal, answer, err)
		}
	}
}
