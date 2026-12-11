package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogContextLimits(t *testing.T) {
	if got := requestLimits("morph/morph-v3-large", protocolOpenAI); got != (modelLimits{Context: 262_144, Input: 262_143, Output: 131_072}) {
		t.Fatalf("Morph limits: %+v", got)
	}
	if got := requestLimits("openai/gpt-5.2", protocolOpenAIResponses).Input; got != 272_000 {
		t.Fatalf("model input = %d", got)
	}
	if got := catalogLimits("proxy/MiniMax-M2.7").Input; got == 0 {
		t.Fatal("case-preserving model ID was not found")
	}
}

func TestCompletionCompactsAtReserveAndPersistsSummary(t *testing.T) {
	const userText = "Keep this latest question verbatim."
	const summary = "The earlier decision was to use UTC."
	previous := message{Role: "user", Text: strings.Repeat("Earlier decision. ", 200)}
	current := message{Role: "user", Text: userText}
	chat := &conversation{id: "test", Messages: []message{previous, {Role: "user", Text: "Keep the recent topic."}, current}}
	completion := completionContext{
		system:  buildMessages(nil, []string{"Use the conversation's decisions."}),
		history: buildMessages(chat.Messages[:2], nil),
		current: buildMessages(chat.Messages[2:], nil), historyEnd: 2,
	}
	tokensBefore := estimateMessages(completion.messages())
	budget := tokensBefore + compactionReserve
	keepRecent := 40
	options := compactionOptions{KeepRecent: &keepRecent}
	request := chatRequest{}
	if err := completion.fit(&request, modelLimits{Input: budget}, protocolOpenAI, options, func(string, []chatMessage, bool) (string, error) {
		t.Fatal("compacted at the exact threshold")
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}

	requests := make(chan chatRequest, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- request
		text := "Reply."
		if len(request.Messages) == 2 {
			text = summary
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", text)
	}))
	defer server.Close()
	mod := Mod{llm: newLLMClient(), results: make(chan workerResult, 4)}
	provider := ProviderConfig{BaseURL: server.URL, Protocol: protocolOpenAI, Model: "morph/morph-v3-large"}
	reserve := requestLimits(provider.Model, provider.Protocol).Input - tokensBefore + 1
	options.Reserve = &reserve
	mod.runCompletion(t.Context(), "test-key", completion, provider, options, &toolRuntime{}, mod.submit)
	if len(requests) != 2 {
		t.Fatalf("request count = %d", len(requests))
	}
	compact, reply := <-requests, <-requests
	if compact.MaxOutputTokens <= 0 || len(compact.Tools) != 0 || reply.MaxOutputTokens != 131_072 {
		t.Fatalf("unexpected output budgets or tools: compact=%d, reply=%d", compact.MaxOutputTokens, reply.MaxOutputTokens)
	}
	if len(reply.Messages) != 4 || reply.Messages[1].Content != historySummaryLabel+"\n"+summary || reply.Messages[2].Content != "Keep the recent topic." || reply.Messages[3].Content != userText {
		t.Fatalf("unexpected compacted request: %+v", reply.Messages)
	}
	for _, want := range []compactionStatus{compactionRunning, compactionDone} {
		if result := <-mod.results; result.kind != "compaction" || result.compaction != want {
			t.Fatalf("expected compaction %s, got %+v", want, result)
		}
	}
	<-mod.results // Visible delta from the actual reply.
	result := <-mod.results
	if result.err != nil || result.summary != (contextSummary{Through: 1, Text: summary, TokensBefore: tokensBefore}) {
		t.Fatalf("unexpected completion result: %+v", result)
	}
	chat.summary = result.summary
	store := &store{path: filepath.Join(t.TempDir(), "settings.json")}
	if err := store.saveChat(chat); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.loadChat(chat.id, store.chatPath(chat.id))
	if err != nil {
		t.Fatal(err)
	}
	if reopened.summary != chat.summary || reopened.Messages[0].Text != previous.Text {
		t.Fatal("history checkpoint or the original conversation was not restored")
	}
}

func TestCompactionKeepsCurrentUserAndWholeToolPairs(t *testing.T) {
	current := []chatMessage{
		{Role: "user", Content: "Review the file."},
		{Role: "assistant", ToolCalls: []chatCall{newChatCall("call1", "read", `{}`)}},
		{Role: "tool", ToolCallID: "call1", Content: strings.Repeat("file text. ", 1_500)},
	}
	completion := completionContext{current: current}
	request := chatRequest{}
	if err := completion.fit(&request, modelLimits{Input: 2_000}, protocolOpenAI, compactionOptions{}, func(_ string, got []chatMessage, split bool) (string, error) {
		if !split || len(got) != 3 || got[1].ToolCalls[0].ID != got[2].ToolCallID {
			t.Fatalf("compaction received incomplete tool rounds: %+v", got)
		}
		return "The file contains the schedule.", nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(request.Messages) != 2 || request.Messages[0].Content != current[0].Content || !strings.Contains(request.Messages[1].Content.(string), "schedule") {
		t.Fatalf("unexpected messages after compacting tools: %+v", request.Messages)
	}
}

func TestRepeatedCompactionStartsAtPreviousKeptBoundary(t *testing.T) {
	completion := completionContext{
		checkpoint: contextSummary{Through: 5, Text: "Earlier checkpoint"},
		history: []chatMessage{
			{Role: "user", Content: strings.Repeat("Previously retained. ", 100), historyIndex: 5},
			{Role: "user", Content: "Recent question", historyIndex: 7},
			{Role: "assistant", Content: "Recent reply", historyIndex: 8},
		},
		current:    []chatMessage{{Role: "user", Content: "Latest question"}},
		historyEnd: 9,
	}
	changed, err := completion.compact(chatRequest{}, 30_000, 100, 27_000, false, func(previous string, messages []chatMessage, split bool) (string, error) {
		if previous != "Earlier checkpoint" || split || len(messages) != 1 || messages[0].historyIndex != 5 {
			t.Fatalf("incorrect previous summary or retained span: %q, %+v", previous, messages)
		}
		return "Updated checkpoint", nil
	})
	if err != nil || !changed || completion.checkpoint.Through != 7 || len(completion.history) != 2 {
		t.Fatalf("incorrect repeated compaction: %+v (%v)", completion, err)
	}
}

func TestProviderOverflowCompactsBeforeRetry(t *testing.T) {
	transport := make(chan chatRequest, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		attempt := len(transport)
		transport <- request
		switch attempt {
		case 0:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"code":"context_length_exceeded","message":"Maximum context length exceeded"}}`)
		case 1:
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Prior context\"}}]}\n\ndata: [DONE]\n\n")
		default:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"code":"context_length_exceeded"}}`)
		}
	}))
	defer server.Close()
	completion := completionContext{
		history:    []chatMessage{{Role: "user", Content: strings.Repeat("Older information. ", 200)}},
		current:    []chatMessage{{Role: "user", Content: "Latest question"}},
		historyEnd: 1,
	}
	mod := Mod{llm: newLLMClient(), results: make(chan workerResult, 4)}
	provider := ProviderConfig{BaseURL: server.URL, Protocol: protocolOpenAI, Model: "morph-v3-large"}
	mod.runCompletion(t.Context(), "test-key", completion, provider, compactionOptions{}, &toolRuntime{}, mod.submit)
	if len(transport) != 3 {
		t.Fatalf("expected original request, summary and one retry, got %d requests", len(transport))
	}
	<-transport
	summaryRequest, retry := <-transport, <-transport
	if len(summaryRequest.Messages) != 2 || !strings.Contains(summaryRequest.Messages[0].Content.(string), "checkpoint") {
		t.Fatal("overflow did not trigger a summary")
	}
	if len(retry.Messages) != 2 || retry.Messages[0].Content != historySummaryLabel+"\nPrior context" || retry.Messages[1].Content != "Latest question" {
		t.Fatalf("unexpected retry context: %+v", retry.Messages)
	}
	for _, want := range []compactionStatus{compactionRunning, compactionDone} {
		if result := <-mod.results; result.kind != "compaction" || result.compaction != want {
			t.Fatalf("expected compaction %s during recovery, got %+v", want, result)
		}
	}
	if result := <-mod.results; result.kind != "retry-start" {
		t.Fatalf("unexpected recovery result: %s", result.kind)
	}
	if result := <-mod.results; result.kind != "done" || result.err == nil || result.summary.Through != 1 {
		t.Fatalf("unexpected final result: %+v", result)
	}
}
