package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestHistoryKeepsBackgroundReplyAndRestoresConversation(t *testing.T) {
	sandbox := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", sandbox)
	case "darwin":
		t.Setenv("HOME", sandbox)
	default:
		t.Setenv("XDG_CONFIG_HOME", sandbox)
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	startAnswer := make(chan struct{})
	oldRequestCanceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			if r.Header.Get("Authorization") != "Bearer local-test" {
				t.Error("missing first provider key")
			}
			fmt.Fprint(w, `{"data":[{"id":"local-chat"}]}`)
			return
		case r.Method == http.MethodGet && r.URL.Path == "/second/models":
			if r.Header.Get("Authorization") != "Bearer second-test" {
				t.Error("missing second provider key")
			}
			fmt.Fprint(w, `{"data":[{"id":"local-chat"},{"id":"second-model"}]}`)
			return
		case r.Method == http.MethodGet && r.URL.Path == "/edited/models":
			if r.Header.Get("Authorization") != "Bearer second-test" {
				t.Error("edited provider did not reuse its saved key")
			}
			fmt.Fprint(w, `{"data":[{"id":"edited-model"}]}`)
			return
		case r.Method == http.MethodPost && r.URL.Path == "/second/chat/completions":
			if r.Header.Get("Authorization") != "Bearer second-test" {
				t.Error("chat request did not use the selected provider's key")
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		var request struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if len(request.Messages) == 0 {
			t.Error("chat request has no messages")
			return
		}
		switch request.Messages[len(request.Messages)-1].Content {
		case "待编辑的消息":
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"编辑前的回复\"}}]}\n\ndata: [DONE]\n\n")
			return
		case "之后的追问":
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"正在生成的旧回复\"}}]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(oldRequestCanceled)
			return
		case "**编辑后的消息**":
			messages := request.Messages
			if len(messages) != 4 || messages[1].Content != "**第一句话**" ||
				messages[2].Role != "assistant" || !strings.Contains(messages[2].Content, "历史回复") {
				t.Errorf("edited request should include only the preceding turn and edited message: %+v", messages)
			}
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"重新生成的回复\"}}]}\n\ndata: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"**思考内容**\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-startAnswer:
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"**流式回复** 🌦️👍🏽👩‍💻🇨🇳\\n\\n\"}}]}\n\n")
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
			return
		}
		select {
		case <-release:
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"| 内容 |\\n| --- |\\n| 历史回复 |\"}}]}\n\ndata: [DONE]\n\n")
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	var clipboard string
	h := newDragHarnessWithHost(t, &module.Host{SetClipboardText: func(value string, complete func(bool)) {
		clipboard = value
		complete(true)
	}})
	typeText := func(id, value string) {
		t.Helper()
		if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: id, Kind: htmlui.EventInput, Value: value}); err != nil {
			t.Fatal(err)
		}
		h.pump()
	}
	markup := func(id string) string {
		t.Helper()
		node, ok := htmlui.NodeByID(h.world, h.page, id)
		if !ok {
			t.Fatal("missing", id)
		}
		value, err := node.Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	waitForMarkup := func(id, expected string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !strings.Contains(markup(id), expected) {
			if time.Now().After(deadline) {
				t.Fatalf("%s is missing %q: %s", id, expected, markup(id))
			}
			if err := h.runtime.Update(0.016); err != nil {
				t.Fatal(err)
			}
			h.pump()
			time.Sleep(time.Millisecond)
		}
	}
	addProvider := func(name, url, key string) {
		t.Helper()
		h.click("pick-model-custom")
		typeText("provider-name", name)
		typeText("base-url", url)
		typeText("api-key", key)
		h.click("fetch-models")
		deadline := time.Now().Add(3 * time.Second)
		for !strings.Contains(markup("provider-model-list"), "local-chat") {
			if time.Now().After(deadline) {
				t.Fatal("provider models did not load", markup("provider-status"))
			}
			if err := h.runtime.Update(0.016); err != nil {
				t.Fatal(err)
			}
			h.pump()
			time.Sleep(time.Millisecond)
		}
		h.click("save-provider")
		if !h.hidden("panel") || h.hidden("model-picker") {
			t.Fatal("saving did not return to model picker", markup("provider-status"))
		}
	}

	h.click("settings-scrim")
	h.click("model-trigger")
	addProvider("本地供应商", server.URL, "local-test")
	addProvider("第二供应商", server.URL+"/second/chat/completions", "second-test")
	picker := markup("model-list")
	if !strings.Contains(picker, "local-chat · 本地供应商") || !strings.Contains(picker, "local-chat · 第二供应商") {
		t.Fatal("picker lost a provider's model", picker)
	}
	h.click("pick-model-1") // The second provider also supplies "local-chat".
	h.click("model-close")
	typeText("prompt", "**第一句话**")
	h.click("send")
	const reasoningToggle, reasoningContent = "reasoning-toggle-0", "reasoning-toggle-0-content"
	const analysisToggle = "tool-group-toggle-0"
	waitForMarkup(analysisToggle, ">深度分析：思考<")
	if !h.hidden(analysisToggle+"-content") || !strings.Contains(markup(analysisToggle+"-content"), reasoningToggle) {
		t.Fatal("the first thought should already be inside the collapsed analysis group")
	}
	if !h.hidden(reasoningContent) || !strings.Contains(markup(reasoningToggle), "正在思考") {
		t.Fatal("reasoning did not start collapsed", markup(reasoningToggle))
	}
	if !strings.Contains(markup("transcript"), "<strong>第一句话</strong>") {
		t.Fatal("user message was not rendered as Markdown")
	}
	h.click(analysisToggle)
	h.click(reasoningToggle)
	waitForMarkup(reasoningContent, "<strong>思考内容</strong>")
	close(startAnswer)
	waitForMarkup("transcript", "<strong>流式回复</strong>")
	for _, stem := range []string{"1f326", "1f44d-1f3fd", "1f469-200d-1f4bb", "1f1e8-1f1f3"} {
		waitForMarkup("transcript", `src="emoji://`+stem+`"`)
	}
	if h.hidden(reasoningContent) || !strings.Contains(markup(reasoningToggle), "已思考") {
		t.Fatal("the expanded reasoning panel did not switch to completed", markup(reasoningToggle))
	}
	h.click(reasoningToggle)
	if !h.hidden(reasoningContent) {
		t.Fatal("reasoning did not collapse")
	}
	h.click("open-history")
	list := markup("history-list")
	if !strings.Contains(list, "第一句话") {
		t.Fatalf("missing title: %s", list)
	}
	_, suffix, found := strings.Cut(list, `id="chat-`)
	if !found {
		t.Fatal("history entry has no action", list)
	}
	id, _, _ := strings.Cut(suffix, `"`)
	chatID := "chat-" + id
	if h.hidden("history-today") || !strings.Contains(markup("history-today"), chatID) {
		t.Fatal("new chat should be in today's group")
	}
	typeText("history-search", "不存在的聊天")
	if h.hidden("history-empty") || !h.hidden("history-today") {
		t.Fatal("unmatched history search should show an empty state")
	}
	typeText("history-search", "流式回复")
	if !h.hidden("history-empty") || !strings.Contains(markup("history-list"), chatID) {
		t.Fatal("history search should match reply text")
	}
	typeText("history-search", "")
	deleteID := "history-delete-" + id
	swipeChat := func(dx float32) {
		t.Helper()
		control, ok := htmlui.ControlByID(h.world, h.page, chatID)
		if !ok {
			t.Fatal("missing history chat control")
		}
		row, _ := htmlui.NodeByID(h.world, h.page, chatID)
		bounds, ok := row.Bounds()
		if !ok {
			t.Fatal("missing history chat bounds")
		}
		x, y := bounds.X+bounds.Width/2, bounds.Y+bounds.Height/2
		for _, event := range []scene.InputEvent{
			{Kind: scene.InputEventPress, Entity: control, X: x, Y: y},
			{Kind: scene.InputEventMove, Entity: control, X: x + dx, Y: y},
			{Kind: scene.InputEventRelease, Entity: control, X: x + dx, Y: y},
		} {
			if err := h.runtime.HandleInput(event); err != nil {
				t.Fatal(err)
			}
			h.pump()
		}
		h.click(chatID) // A release over the pressed control can also emit a click.
	}
	swipeChat(-64)
	if h.hidden(deleteID) || h.hidden("history-page") {
		t.Fatal("swiping left should reveal delete without opening the chat")
	}
	if err := h.runtime.HandleInput(scene.InputEvent{Kind: scene.InputEventKeyDown, Key: input.KeyEscape}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	if !h.hidden(deleteID) || h.hidden("history-page") {
		t.Fatal("Escape should close the row action")
	}
	h.click("settings-scrim")
	h.click("new-chat")
	typeText("prompt", "未发送的草稿")
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(configDir, "onecha", "history", id+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "历史回复") && strings.Contains(string(data), `"type":"reasoning"`) && strings.Contains(string(data), `"type":"message"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background reply was not saved")
		}
		if err := h.runtime.Update(0.016); err != nil {
			t.Fatal(err)
		}
		h.pump()
		time.Sleep(time.Millisecond)
	}
	if got := markup("transcript"); strings.Contains(got, "历史回复") {
		t.Fatalf("reply appeared in new chat: %s", got)
	}
	h.click("open-history")
	h.click("chat-" + id)
	waitForMarkup(analysisToggle, ">深度分析<")
	if got := markup("transcript"); !strings.Contains(got, "<td>历史回复</td>") || strings.Contains(got, "未发送的草稿") || !h.hidden(reasoningContent) {
		t.Fatal("wrong conversation", got)
	}
	if h.hidden("message-copy-0") || h.hidden("message-edit-0") || h.top("message-copy-0") != h.top("message-edit-0") {
		t.Fatal("copy and edit should be visible on the same row")
	}
	h.click("message-copy-0")
	waitForMarkup("transcript", ">已复制<")
	if clipboard != "**第一句话**" {
		t.Fatalf("copied text = %q", clipboard)
	}
	h.click("message-edit-0")
	editor, ok := htmlui.ControlByID(h.world, h.page, "message-edit-input")
	if !ok || htmlui.ControlValue(h.world, editor) != "**第一句话**" {
		t.Fatal("editor did not load the original Markdown")
	}
	typeText("message-edit-input", "取消的修改")
	h.click("message-edit-cancel")
	if got := markup("transcript"); strings.Contains(got, "取消的修改") || !strings.Contains(got, "<strong>第一句话</strong>") {
		t.Fatal("cancel did not restore the original message", got)
	}
	typeText("prompt", "待编辑的消息")
	h.click("send")
	waitForMarkup("transcript", "编辑前的回复")
	waitForMarkup("stop", " hidden")
	typeText("prompt", "之后的追问")
	h.click("send")
	waitForMarkup("transcript", "正在生成的旧回复")
	h.click("message-edit-2")
	typeText("message-edit-input", "**编辑后的消息**")
	h.click("message-edit-send")
	waitForMarkup("transcript", "<strong>编辑后的消息</strong>")
	waitForMarkup("transcript", "重新生成的回复")
	waitForMarkup("stop", " hidden")
	select {
	case <-oldRequestCanceled:
	case <-time.After(3 * time.Second):
		t.Fatal("the superseded request was not canceled")
	}
	if got := markup("transcript"); !strings.Contains(got, "<strong>第一句话</strong>") ||
		!strings.Contains(got, "<td>历史回复</td>") || strings.Contains(got, "待编辑的消息") ||
		strings.Contains(got, "编辑前的回复") || strings.Contains(got, "之后的追问") || strings.Contains(got, "正在生成的旧回复") {
		t.Fatal("edit did not replace the conversation from the edited message onward", got)
	}
	h.click("open-history")
	if got := markup("history-list"); strings.Count(got, `id="history-row-`) != 1 ||
		!strings.Contains(got, chatID) || !strings.Contains(markup(chatID), `aria-current="true"`) {
		t.Fatal("edit switched away from the current conversation", got)
	}
	h.click("settings-scrim")
	h.click("new-chat")
	field, _ := htmlui.ControlByID(h.world, h.page, "prompt")
	if got := htmlui.ControlValue(h.world, field); got != "未发送的草稿" {
		t.Fatalf("restored draft = %q", got)
	}

	h.click("open-settings")
	h.click("open-providers")
	providers := markup("providers-list")
	toggleID := ""
	for button := range strings.SplitSeq(providers, "<button ") {
		tag, _, _ := strings.Cut(button, ">")
		if !strings.Contains(tag, `aria-label="第二供应商"`) {
			continue
		}
		_, suffix, ok := strings.Cut(tag, `id="provider-toggle-`)
		if ok {
			id, _, _ := strings.Cut(suffix, `"`)
			toggleID = "provider-toggle-" + id
			break
		}
	}
	if toggleID == "" {
		t.Fatal("missing provider switch", providers)
	}
	editID := "provider-edit-" + strings.TrimPrefix(toggleID, "provider-toggle-")
	h.click(editID)
	typeText("base-url", server.URL+"/edited")
	h.click("provider-response")
	h.click("save-provider")
	if h.hidden("providers-page") {
		t.Fatal("saving with the key left blank failed", markup("provider-status"))
	}
	h.click(toggleID)
	if got := markup(toggleID); !strings.Contains(got, `aria-checked="false"`) {
		t.Fatal("provider switch did not turn off", got)
	}
	h.click("settings-scrim")
	h.click("model-trigger")
	if got := markup("model-list"); !strings.Contains(got, "本地供应商") || strings.Contains(got, "第二供应商") {
		t.Fatal("disabled provider still appears in model picker", got)
	}

	h = newDragHarness(t)
	h.click("open-providers")
	h.click(editID)
	if !strings.Contains(markup("provider-response"), `aria-checked="true"`) ||
		!strings.Contains(markup("provider-model-list"), "second-model") {
		t.Fatal("edited protocol and saved models did not survive restart")
	}
	h.click("fetch-models")
	waitForMarkup("provider-model-list", "edited-model")
	h.click("cancel-provider")
	if got := markup(toggleID); !strings.Contains(got, `aria-checked="false"`) {
		t.Fatal("disabled state did not survive restart", got)
	}
	h.click(toggleID)
	if got := markup(toggleID); !strings.Contains(got, `aria-checked="true"`) {
		t.Fatal("provider switch did not turn back on", got)
	}
	h.click("back-settings")

	h.click("back-history")
	h.click("chat-" + id)
	if got := markup("transcript"); !strings.Contains(got, "第一句话") || !strings.Contains(got, "历史回复") ||
		!strings.Contains(got, "编辑后的消息") || !strings.Contains(got, "重新生成的回复") || strings.Contains(got, "之后的追问") {
		t.Fatal("conversation after restart", got)
	}
	h.click("open-history")
	swipeChat(-64)
	if h.hidden(deleteID) {
		t.Fatal("swiping left should reveal delete after restart")
	}
	path := filepath.Join(configDir, "onecha", "history", id+".jsonl")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("chat was removed before tapping delete: %v", err)
	}
	h.click(deleteID)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("deleted chat file still exists, stat error = %v", err)
	}
	if strings.Contains(markup("history-list"), "第一句话") {
		t.Fatal("deleted chat remained in history list")
	}
}

func TestComposerSendsCommandTextAndRunsModelToolCall(t *testing.T) {
	config := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", config)
	case "darwin":
		t.Setenv("HOME", config)
	default:
		t.Setenv("XDG_CONFIG_HOME", config)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(dir, "onecha", "skills", "demo")
	if err := os.MkdirAll(skill, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("Loaded from skill."), 0600); err != nil {
		t.Fatal(err)
	}
	const prompt = "use skill://demo"
	const firstThought = "先加载技能"
	const progress = "正在收集资料。"
	const secondThought = "根据工具结果整理回复"
	const final = "Received the skill through a tool result."
	const httpOutput = "Weather: sunny"
	const httpOutputEnd = "End of forecast"
	const autoOutput = "Automatically approved."
	releaseHTTP := make(chan struct{})
	releaseFinal := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/weather":
			select {
			case <-releaseHTTP:
				fmt.Fprint(w, strings.Repeat(httpOutput+"\n", 24)+httpOutputEnd)
			case <-r.Context().Done():
			}
			return
		case "/deny":
			t.Error("denied request reached the server")
			w.WriteHeader(http.StatusInternalServerError)
			return
		case "/auto-pending", "/auto-next":
			fmt.Fprint(w, autoOutput)
			return
		}
		var request struct {
			Messages []struct {
				Role, Content string
				ToolCallID    string `json:"tool_call_id"`
			}
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) == 0 {
			t.Errorf("invalid model request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if system := request.Messages[0]; system.Role != "system" || !strings.Contains(system.Content, "先调用工具") {
			t.Errorf("missing default tool instructions: %+v", system)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		last := request.Messages[len(request.Messages)-1]
		switch last.Role {
		case "user":
			if last.Content != prompt {
				t.Errorf("unexpected user text %q", last.Content)
			}
			var advertised bool
			for _, tool := range request.Tools {
				advertised = advertised || tool.Function.Name == "use"
			}
			if !advertised {
				t.Error("missing use declaration")
			}
			for _, delta := range []string{"**", firstThought, "**"} {
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":%q}}]}\n\n", delta)
			}
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", progress)
			modelTools := []string{"http://" + r.Host + "/weather", "skill://demo", "http://" + r.Host + "/deny",
				"http://" + r.Host + "/auto-pending", "http://" + r.Host + "/auto-next"}
			for index, uri := range modelTools {
				args, _ := json.Marshal(map[string]string{"uri": uri})
				fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":%d,"id":"call_%d","type":"function","function":{"name":"use","arguments":%q}}]}}]}`+"\n\n", index, index, args)
			}
		case "tool":
			if last.ToolCallID == "final_check" {
				select {
				case <-releaseFinal:
				case <-r.Context().Done():
					return
				}
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n", final)
				break
			}
			outputs := []string{httpOutput, "Loaded from skill.", "用户拒绝了本次调用", autoOutput, autoOutput}
			const toolResultStart = 3 // system, user, and assistant messages
			if len(request.Messages) != toolResultStart+len(outputs) {
				t.Errorf("unexpected request messages %+v", request.Messages)
			} else {
				for i, output := range outputs {
					result := request.Messages[toolResultStart+i]
					if result.ToolCallID != fmt.Sprintf("call_%d", i) || !strings.Contains(result.Content, output) {
						t.Errorf("unexpected tool result %+v", result)
					}
				}
			}
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":%q}}]}\n\n", secondThought)
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"final_check","type":"function","function":{"name":"use","arguments":"{\"uri\":\"skill://missing\"}"}}]}}]}`)
		default:
			t.Errorf("unexpected role %q", last.Role)
		}
		fmt.Fprint(w, "\ndata: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)
	appDir := filepath.Join(dir, "onecha")
	settings := fmt.Sprintf(`{"channels":[{"id":"test","protocol":"openai","baseUrl":%q,"model":"local","enabled":true}]}`, server.URL)
	if err := os.WriteFile(filepath.Join(appDir, "settings.json"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	secrets := filepath.Join(appDir, "secrets")
	if err := os.MkdirAll(secrets, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secrets, fmt.Sprintf("%x", sha256.Sum256([]byte("test")))), []byte("test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	h := newDragHarness(t)
	h.click("settings-scrim")
	if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: "prompt", Kind: htmlui.EventInput, Value: prompt}); err != nil {
		t.Fatal(err)
	}
	h.pump()
	h.click("send")
	markup := func(id string) string {
		t.Helper()
		node, ok := htmlui.NodeByID(h.world, h.page, id)
		if !ok {
			return ""
		}
		value, err := node.Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	waitFor := func(id, expected string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !strings.Contains(markup(id), expected) {
			if time.Now().After(deadline) {
				t.Fatalf("%s missing %q: %s", id, expected, markup(id))
			}
			if err := h.runtime.Update(0.016); err != nil {
				t.Fatal(err)
			}
			h.pump()
			time.Sleep(time.Millisecond)
		}
	}
	waitFor("tool-detail", "/weather")
	const httpToggle, httpContent = "tool-toggle-0", "tool-toggle-0-content"
	waitFor(httpToggle, "等待授权")
	const firstGroup = "tool-group-toggle-0"
	const groupToggle = "tool-group-toggle-1"
	const groupContent = groupToggle + "-content"
	const runningLabel = ">深度分析：网络请求<"
	const finishedLabel = ">深度分析<"
	waitFor(firstGroup, finishedLabel)
	waitFor(groupToggle, runningLabel)
	waitFor(firstGroup, `src="icon://chevron-right"`)
	waitFor(groupToggle, `src="icon://chevron-right"`)
	waitFor(groupToggle, `src="icon://loader-circle"`)
	waitFor(groupToggle, `class="icon spinner"`)
	if !h.hidden(groupContent) {
		t.Fatal("the first tool call should already be grouped and collapsed")
	}
	const firstToggle, secondToggle = "reasoning-toggle-0", "reasoning-toggle-1"
	const firstContent, secondContent = firstToggle + "-content", secondToggle + "-content"
	if !strings.Contains(markup(firstGroup+"-content"), firstToggle) || !strings.Contains(markup(groupContent), httpToggle) || markup("tool-toggle-1") != "" {
		t.Fatal("the progress message should separate the first thought from the pending request")
	}
	for _, id := range []string{firstToggle, httpToggle} {
		node, _ := htmlui.NodeByID(h.world, h.page, id)
		if _, visible := node.Bounds(); visible {
			t.Fatalf("%s is visible outside the collapsed analysis group", id)
		}
	}
	h.click(firstGroup)
	if !h.hidden(groupContent) {
		t.Fatal("opening the first analysis group also opened the second")
	}
	h.click(groupToggle)
	waitFor(firstToggle, "已思考")
	h.click(firstToggle)
	waitFor(firstContent, "<strong>"+firstThought+"</strong>")
	waitFor(httpToggle, "网络请求")
	if h.hidden("tool-approval") || !h.hidden(httpContent) || !strings.Contains(markup(httpToggle), `aria-expanded="false"`) {
		t.Fatal("approval or initial collapse state is incorrect")
	}
	h.click("tool-allow")
	waitFor(httpToggle, "执行中")
	waitFor(groupToggle, runningLabel)
	waitFor(groupToggle, `aria-expanded="true"`)
	h.click(httpToggle)
	waitFor(httpContent, "等待工具输出")
	close(releaseHTTP)
	waitFor("tool-detail", "/deny")
	waitFor("tool-toggle-1", "已完成")
	waitFor("tool-toggle-1", "技能 · demo")
	waitFor(httpToggle, "已完成")
	waitFor(httpContent, httpOutputEnd)
	output, _ := htmlui.NodeByID(h.world, h.page, httpContent)
	if bounds, ok := output.Bounds(); !ok || bounds.Height != 300 {
		t.Fatalf("expanded tool output bounds = %+v, want height 300", bounds)
	}
	area, ok := output.ScrollContainer()
	if !ok {
		t.Fatal("expanded tool output has no scroll container")
	}
	if scroll, ok := h.world.Get[scene.UIScroll](area); !ok || !scroll.Vertical || scroll.ContentSize.Y() <= scroll.ViewportSize.Y() {
		t.Fatalf("long tool output is not vertically scrollable: %+v", scroll)
	}
	h.click(httpToggle)
	if !h.hidden(httpContent) {
		t.Fatal("tool output did not collapse")
	}
	h.click("tool-deny")
	waitFor("tool-toggle-2", "已拒绝")
	waitFor("tool-detail", "/auto-pending")
	waitFor("tool-toggle-3", "等待授权")
	h.click("approval-trigger")
	if h.hidden("approval-menu") || h.top("approval-menu") >= h.top("approval-trigger") || h.hidden("approval-ask-check") {
		t.Fatal("approval menu did not open above the shield with Ask selected")
	}
	h.click("approval-allow-all")
	if !h.hidden("approval-menu") || !h.hidden("tool-approval") {
		t.Fatal("Allow All did not close the menu and dismiss the pending approval")
	}
	waitFor("approval-icon", `src="icon://shield-orange"`)
	waitFor("tool-toggle-3", "已完成")
	waitFor("tool-toggle-4", "已完成")
	waitFor("tool-toggle-5", "执行失败")
	waitFor(groupToggle, ">深度分析：思考<")
	waitFor(groupToggle, `class="icon spinner"`)
	close(releaseFinal)
	waitFor("transcript", final)
	assertTimeline := func() {
		t.Helper()
		transcript := markup("transcript")
		remaining := transcript
		for _, entry := range []string{firstGroup + "\"", firstToggle + "\"", progress, groupToggle + "\"", "tool-toggle-0\"", "tool-toggle-4\"", secondToggle + "\"", "tool-toggle-5\"", final} {
			_, after, found := strings.Cut(remaining, entry)
			if !found {
				t.Fatalf("timeline entry %q is missing or out of order: %s", entry, transcript)
			}
			remaining = after
		}
		details := markup(groupContent)
		if strings.Contains(details, firstToggle) || !strings.Contains(details, secondToggle) || strings.Contains(details, progress) || strings.Contains(details, final) || strings.Count(transcript, `class="message-disclosure tool-group"`) != 2 {
			t.Fatal("expected two chronological analysis groups on either side of the progress message", transcript)
		}
	}
	assertTimeline()
	waitFor(groupToggle, finishedLabel)
	waitFor(groupToggle, `src="icon://check-complete"`)
	waitFor(groupToggle, `data-status="complete"`)
	if strings.Contains(markup(groupToggle), "spinner") {
		t.Fatal("completed tool group still has a spinning icon")
	}
	if h.hidden(groupContent) {
		t.Fatal("new tool calls collapsed the open group")
	}
	waitFor(secondToggle, "已思考")
	if h.hidden(firstContent) || !h.hidden(secondContent) {
		t.Fatal("the second thought did not get its own collapsed panel")
	}
	h.click(secondToggle)
	waitFor(secondContent, secondThought)
	h.click(groupToggle)
	if !h.hidden(groupContent) {
		t.Fatal("tool group did not collapse")
	}
	h.click(groupToggle)
	if h.hidden(groupContent) || h.hidden(secondContent) {
		t.Fatal("reopening the tool group lost the expanded thought")
	}
	h.click(firstToggle)
	if !h.hidden(firstContent) || h.hidden(secondContent) || strings.Contains(markup(firstContent), secondThought) {
		t.Fatal("reasoning panels did not keep independent content and expansion")
	}
	if !h.hidden("tool-approval") || !h.hidden("stop") {
		t.Fatal("approval or stop control remained visible after completion")
	}
	if err := h.runtime.Close(); err != nil {
		t.Fatal(err)
	}
	h = newDragHarness(t)
	h.click("settings-scrim")
	waitFor("approval-icon", `src="icon://shield-orange"`)
	h.click("approval-trigger")
	if h.hidden("approval-allow-all-check") || !h.hidden("approval-ask-check") {
		t.Fatal("Allow All menu option was not restored after restart")
	}
	h.click("approval-ask")
	waitFor("approval-icon", `src="icon://shield"`)
	if err := h.runtime.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(appDir, "history", "*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("saved chats = %v, %v", files, err)
	}
	chatID := strings.TrimSuffix(filepath.Base(files[0]), ".jsonl")
	const legacy = `{"type":"meta","version":1,"updated":"2024-01-01T00:00:00Z"}
{"type":"message","id":"0","role":"user","text":"Legacy request"}
{"type":"reasoning","id":"1","text":"Legacy "}
{"type":"reasoning","id":"1","text":"thought"}
{"type":"message","id":"1","role":"assistant","text":"Legacy answer"}
{"type":"message","id":"2","role":"system","text":"weather__lookup：Legacy tool output"}
{"type":"message","id":"3","role":"system","text":"weather__lookup：工具调用失败：超时"}
{"type":"message","id":"4","role":"system","text":"use：Legacy resource output"}
{"type":"message","id":"5","role":"system","text":"请求失败：服务不可用"}
`
	if err := os.WriteFile(filepath.Join(appDir, "history", "legacy.jsonl"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	h = newDragHarness(t)
	h.click("settings-scrim")
	h.click("approval-trigger")
	if h.hidden("approval-ask-check") || !h.hidden("approval-allow-all-check") {
		t.Fatal("Ask menu option was not restored after restart")
	}
	h.click("approval-scrim")
	h.click("open-history")
	h.click("chat-" + chatID)
	assertTimeline()
	waitFor(firstGroup, finishedLabel)
	waitFor(groupToggle, finishedLabel)
	waitFor(groupToggle, `src="icon://check-complete"`)
	if !h.hidden(firstGroup+"-content") || !h.hidden(groupContent) {
		t.Fatal("both restored analysis groups should be collapsed")
	}
	h.click(firstGroup)
	h.click(groupToggle)
	waitFor(firstToggle, "已思考")
	waitFor(secondToggle, "已思考")
	if !h.hidden(firstContent) || !h.hidden(secondContent) {
		t.Fatal("restored reasoning panels were expanded by default")
	}
	h.click(firstToggle)
	waitFor(firstContent, "<strong>"+firstThought+"</strong>")
	h.click(secondToggle)
	waitFor(secondContent, secondThought)
	waitFor(httpToggle, "已完成")
	waitFor(httpToggle, "网络请求")
	if !h.hidden(httpContent) {
		t.Fatal("restored tool output was expanded by default")
	}
	h.click(httpToggle)
	waitFor(httpContent, httpOutput)
	h.click("open-history")
	h.click("chat-legacy")
	waitFor(firstGroup, finishedLabel)
	waitFor(groupToggle, finishedLabel)
	_, afterLegacyText, found := strings.Cut(markup("transcript"), "Legacy answer")
	if !found || !strings.Contains(afterLegacyText, groupToggle) {
		t.Fatal("legacy tool notices should follow the assistant text in their own group")
	}
	h.click(firstGroup)
	waitFor(firstToggle, "已思考")
	h.click(firstToggle)
	waitFor(firstContent, "Legacy thought")
	h.click(groupToggle)
	waitFor("tool-toggle-0", "已完成")
	waitFor("tool-toggle-1", "执行失败")
	waitFor("tool-toggle-2", "资源调用")
	waitFor("transcript", "请求失败：服务不可用")
	if !h.hidden("tool-toggle-0-content") {
		t.Fatal("legacy tool output was expanded by default")
	}
	h.click("tool-toggle-0")
	waitFor("tool-toggle-0-content", "Legacy tool output")
	shortOutput, _ := htmlui.NodeByID(h.world, h.page, "tool-toggle-0-content")
	if bounds, ok := shortOutput.Bounds(); !ok || bounds.Height >= 300 {
		t.Fatalf("short tool output bounds = %+v, want height below 300", bounds)
	}
}
