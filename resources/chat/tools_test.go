package chat

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func callTool(t *testing.T, r *toolRuntime, name string, arguments any) (string, error) {
	t.Helper()
	entry, ok := r.tools[name]
	if !ok {
		t.Fatalf("tool %q was not advertised", name)
	}
	args, err := json.Marshal(arguments)
	if err != nil {
		t.Fatal(err)
	}
	return r.call(t.Context(), entry, args)
}

func TestToolLabels(t *testing.T) {
	pluginTool := tool{Plugin: &Plugin{ID: "notes", Name: "笔记插件"}, Name: "lookup"}
	mcpTool := tool{Server: "天气服务", Name: "lookup"}
	r := toolRuntime{tools: map[string]tool{"plugin_lookup": pluginTool, "mcp_lookup": mcpTool}}
	use := tool{Builtin: "use", Name: "use"}
	for _, tc := range []struct {
		entry tool
		args  string
		want  string
	}{
		{tool{Builtin: "shell", Name: "shell"}, `{"command":"pwd"}`, "Shell"},
		{pluginTool, `{}`, "笔记插件 · lookup"},
		{mcpTool, `{}`, "天气服务 · lookup"},
		{use, `{"schema":"plugin","host":"notes","method":"lookup"}`, "笔记插件 · lookup"},
		{use, `{"schema":"mcp","host":"天气服务","method":"lookup"}`, "天气服务 · lookup"},
		{use, `{"schema":"https","host":"example.com/api"}`, "网络请求"},
		{use, `{"schema":"fs","host":"note.txt","method":"read"}`, "读取文件"},
		{use, `{"schema":"fs","method":"patch","payload":"..."}`, "编辑文件"},
		{use, `{"schema":"skill","host":"review"}`, "技能 · review"},
		{use, `{"uri":"plugin://notes/lookup?id=1"}`, "笔记插件 · lookup"},
		{use, `{"uri":"mcp://天气服务/lookup?id=1"}`, "天气服务 · lookup"},
		{use, `{"uri":"mcp://missing/lookup"}`, "MCP 调用"},
		{use, `{"uri":"https://example.com/"}`, "网络请求"},
		{use, `{"uri":"fs://stat?file=note.txt"}`, "查看文件信息"},
		{use, `{"uri":"fs://read?file=note.txt&lines=1,3"}`, "读取文件"},
		{use, `{"uri":"fs://grep?file=note.txt&keyword=test"}`, "搜索文件内容"},
		{use, `{"uri":"fs://patch?diff=..."}`, "编辑文件"},
		{use, `{"uri":"skill://review"}`, "技能 · review"},
		{tool{Builtin: "list", Name: "list"}, `{"command":"extension-tools"}`, "扩展工具列表"},
		{tool{Builtin: "list", Name: "list"}, `{"command":"extension-tools","refresh":true}`, "刷新扩展工具列表"},
		{use, `{}`, "资源调用"},
	} {
		if got := r.toolLabel(tc.entry, json.RawMessage(tc.args)).text(chinese); got != tc.want {
			t.Errorf("tool %s with %s: label = %q, want %q", tc.entry.Name, tc.args, got, tc.want)
		}
	}
}

func TestListExtensionTools(t *testing.T) {
	active := newMCPPlugin("demo", "https://demo.test/mcp", true)
	disabled := newMCPPlugin("offline", "https://offline.test/mcp", false)
	get := tool{
		Server: active.Name, URL: active.MCPURL, Name: "get", Description: "Get an item",
		Schema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"}}}`),
	}
	m := Mod{
		settings: Settings{Plugins: []Plugin{active, disabled}},
		pluginDiscoveries: map[string]pluginDiscovery{
			active.key(): {tools: []tool{get}},
		},
	}
	r := m.toolRuntime()
	defer r.close()
	for _, args := range []string{`{}`, `{"refresh":true}`, `{"command":"unknown"}`, `{"command":"extension-tools","refresh":"true"}`} {
		if _, err := callTool(t, r, "list", json.RawMessage(args)); err == nil {
			t.Errorf("list accepted %s", args)
		}
	}
	got, err := callTool(t, r, "list", json.RawMessage(`{"command":"extension-tools"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"demo__get", `{"schema":"mcp","host":"demo","method":"get"}`, get.Description, string(get.Schema),
		"demo  已启用", "offline  已停用",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q from list:\n%s", want, got)
		}
	}
	for name, entry := range r.tools {
		if entry.Builtin == "" {
			continue
		}
		if strings.Contains(got, "- "+name+"  ") || strings.Contains(got, entry.Description) || strings.Contains(got, string(entry.Schema)) {
			t.Errorf("list included builtin %s:\n%s", name, got)
		}
	}
}

func TestFileAndHTTPCommands(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("一\r\ntwo\nthree"), 0600); err != nil {
		t.Fatal(err)
	}
	r := (&Mod{settings: Settings{FileRoots: []string{dir}}}).toolRuntime()
	for uri, want := range map[string]string{
		"fs://read?file=note.txt":           "一\r\ntwo\nthree",
		"fs://read?file=note.txt&lines=1,1": "一\r\n",
		"fs://read?file=note.txt&lines=2,3": "two\nthree",
		"fs://read?file=note.txt&lines=3,9": "three",
		"fs://grep?file=note.txt&keyword=t": "2: two\n3: three",
		"fs://grep?file=note.txt&keyword=T": "未找到匹配行",
	} {
		got, err := callTool(t, r, "use", map[string]string{"uri": uri})
		if err != nil || got != want {
			t.Errorf("%s = %q, %v", uri, got, err)
		}
	}
	for _, uri := range []string{
		"file://note.txt/", "file://note.txt/?offset=5-8", "file://note.txt/?line=2-3",
		"fs://read?file=note.txt&lines=0,1", "fs://read?file=note.txt&lines=4,5",
		"fs://read?file=note.txt&lines=2,1", "fs://read?file=note.txt&lines=2-3",
		"fs://read?file=note.txt&offset=1-3", "fs://read?file=note.txt&line=1-3",
		"fs://read?file=note.txt&lines=", "fs://read?file=note.txt&lines=1,2&lines=1,1",
		"fs://grep?file=note.txt&keyword=", "fs://grep?file=note.txt&keyword=t&lines=1,2",
	} {
		if _, err := callTool(t, r, "use", map[string]string{"uri": uri}); err == nil {
			t.Error("accepted", uri)
		}
	}
	if runtime.GOOS != "windows" {
		target := filepath.Join(t.TempDir(), "outside")
		os.WriteFile(target, []byte("outside"), 0600)
		if err := os.Symlink(target, filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		if _, err := callTool(t, r, "use", map[string]string{"uri": "fs://read?file=link"}); err == nil {
			t.Fatal("escaped file root")
		}
	}
	const body = `{"name":"two words","quote":"a\"b"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		data, _ := io.ReadAll(req.Body)
		if req.URL.RawQuery != "id=1" {
			t.Errorf("query: %s", req.URL)
		}
		switch req.Method {
		case "POST":
			if string(data) != body || req.Header.Get("X-Test") != "two words" {
				t.Errorf("POST %s, headers %v", data, req.Header)
			}
		case "GET":
		default:
			t.Error(req.Method)
		}
		fmt.Fprint(w, "answer")
	}))
	defer srv.Close()
	for _, args := range []map[string]any{
		{"uri": srv.URL + "/?id=1"},
		{"uri": srv.URL + "/?id=1", "method": "POST", "headers": map[string]string{"X-Test": "two words"}, "body": body},
	} {
		got, err := callTool(t, r, "use", args)
		if err != nil || !strings.Contains(got, "answer") {
			t.Fatal(got, err)
		}
	}
}

func TestExecutablePluginPackage(t *testing.T) {
	var pkg bytes.Buffer
	archive := zip.NewWriter(&pkg)
	for path, source := range map[string]string{
		"manifest.json":          `{"id":"demo","name":"Demo","entry":"main.js","skills":["skills/review/SKILL.md"],"permissions":{"filesystemWrite":true}}`,
		"skills/review/SKILL.md": "Check every row.",
		"main.js": `
   if (onecha !== oneach) throw new Error('missing legacy plugin alias')
   onecha.registerTool({
    name:'lookup',description:'Look up an ID',
    inputSchema:{type:'object',properties:{id:{type:'integer'},code:{type:'string'}},required:['id','code']},
    handler: async ({id,code}) => ({id,code})
   })
   oneach.registerCommand({
    path:['file','edit'],inputSchema:{type:'object',properties:{path:{type:'string'}},required:['path']},
    handler:({path})=>{oneach.file.write(path,'updated');return 'saved'}
   })
  `,
	} {
		w, err := archive.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, source)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(pkg.Bytes()) }))
	defer server.Close()
	p, err := installPlugin(t.Context(), server.Client(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defs, err := runPlugin(t.Context(), pluginJob{Script: p.Script})
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(defs), &p.Script.Definitions); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store := store{path: filepath.Join(dir, "settings.json")}
	if err := store.save(Settings{Plugins: []Plugin{p}, FileRoots: []string{dir}}); err != nil {
		t.Fatal(err)
	}
	r := (&Mod{settings: store.load()}).toolRuntime()
	for uri, want := range map[string]string{
		"plugin://demo/lookup?id=1&code=001": `{"id":1,"code":"001"}`,
		"skill://review":                     "Check every row.",
	} {
		got, err := callTool(t, r, "use", map[string]string{"uri": uri})
		if got != want || err != nil {
			t.Fatalf("%s = %q, %v", uri, got, err)
		}
	}
	if got, err := callTool(t, r, "use", json.RawMessage(`{"schema":"plugin","host":"demo","method":"lookup","payload":{"id":2,"code":"001"}}`)); err != nil || got != `{"id":2,"code":"001"}` {
		t.Fatal(got, err)
	}
	var editName string
	for name, entry := range r.tools {
		if entry.Command == "file edit" {
			editName = name
			break
		}
	}
	got, err := callTool(t, r, editName, map[string]string{"path": "example.php"})
	if err != nil || got != "saved" {
		t.Fatal(got, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "example.php")); err != nil || string(data) != "updated" {
		t.Fatal(string(data), err)
	}
	list, err := callTool(t, r, "list", json.RawMessage(`{"command":"extension-tools"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"file edit", `{"schema":"plugin","host":"demo","method":"lookup"}`, `{"schema":"skill","host":"review"}`} {
		if !strings.Contains(list, item) {
			t.Error(list)
		}
	}
	if err := checkPluginCommands([]Plugin{p, p}); err == nil {
		t.Fatal("duplicate file edit accepted")
	}
	p.Script.Definitions = []pluginDefinition{{Path: []string{"edit"}}}
	if err := checkPluginCommands([]Plugin{p}); err != nil {
		t.Fatalf("removed builtin still reserved: %v", err)
	}
	for _, name := range []string{"use", "shell", "list", "list extension-tools"} {
		p.Script.Definitions = []pluginDefinition{{Path: strings.Fields(name)}}
		if err := checkPluginCommands([]Plugin{p}); err == nil {
			t.Fatalf("builtin %s command replaced", name)
		}
	}
}

func TestLegacyCommandHistory(t *testing.T) {
	got := buildMessages([]message{{Role: "user", Text: "use skill://review"}, {Role: "assistant", Text: "Check every row.", Resource: true}, {Role: "user", Text: "Review this."}}, nil)
	if len(got) != 2 || !strings.Contains(got[0].Content.(string), "Check every row.") {
		t.Fatal(got)
	}
}

func TestShellPipeAndApproval(t *testing.T) {
	if mobileHost() || runtime.GOOS == "windows" {
		t.Skip("Unix shell pipeline")
	}
	r := (&Mod{}).toolRuntime()
	got, err := callTool(t, r, "shell", map[string]string{"command": "printf '%s' 'one two' | tr ' ' '-'"})
	if err != nil || !strings.Contains(got, `"stdout":"one-two"`) {
		t.Fatal(got, err)
	}
	r.approve = func(context.Context, string) error { return fmt.Errorf("denied") }
	got, err = r.call(t.Context(), r.tools["shell"], json.RawMessage(`{"command":"echo approved"}`))
	if err == nil || got != "" {
		t.Fatal("unapproved command", got, err)
	}
}

func TestListThenCallAcrossModelRounds(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		requests++
		switch requests {
		case 1, 2:
			name, args := "list", `{"command":"extension-tools"}`
			if requests == 2 {
				if !bytes.Contains(body, []byte(`{\"schema\":\"skill\",\"host\":\"testing\"}`)) {
					t.Error("missing listing in followup")
				}
				name, args = "use", `{"schema":"skill","host":"testing"}`
			}
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_%d\",\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n", requests, name, args)
		case 3:
			if !bytes.Contains(body, []byte("Use fixtures.")) {
				t.Error("missing skill in followup")
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"finished"}}]}`+"\n\n")
		default:
			t.Error("extra model request")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	mod := Mod{llm: newLLMClient(), results: make(chan workerResult, 16), settings: Settings{Plugins: []Plugin{{Enabled: true, Skills: map[string]string{"testing": "Use fixtures."}}}}}
	provider := ProviderConfig{BaseURL: server.URL, Protocol: protocolOpenAI, Model: "model"}
	mod.runCompletion(t.Context(), "key", completionContext{}, provider, compactionOptions{}, mod.toolRuntime(), mod.submit)
	if requests != 3 {
		t.Fatal("requests", requests)
	}
	for len(mod.results) > 0 {
		if result := <-mod.results; result.err != nil {
			t.Fatal(result.err)
		}
	}
}

func testMCPServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "lookup", Version: "1"}, nil)
	type getInput struct {
		Key string `json:"key"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "get"}, func(ctx context.Context, req *mcp.CallToolRequest, arg getInput) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: arg.Key}}}, nil, nil
	})
	type input struct {
		ID int `json:"id"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "lookup"}, func(ctx context.Context, req *mcp.CallToolRequest, arg input) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("id=%d", arg.ID)}}}, nil, nil
	})
	return server
}

func TestMCPWorker(t *testing.T) {
	if os.Args[len(os.Args)-1] != "--serve-oneach-test" {
		return
	}
	if err := testMCPServer().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestMCPResourceTransports(t *testing.T) {
	server := testMCPServer()
	h := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	defer h.Close()
	endpoints := map[string]string{"http": h.URL + "/mcp"}
	if !mobileHost() {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		argv, _ := json.Marshal([]string{exe, "-test.run=^TestMCPWorker$", "--", "--serve-oneach-test"})
		endpoints["stdio"] = string(argv)
	}
	for kind, endpoint := range endpoints {
		t.Run(kind, func(t *testing.T) {
			r := (&Mod{settings: Settings{Plugins: []Plugin{newMCPPlugin("demo", endpoint, true)}}}).toolRuntime()
			defer r.close()
			list, err := callTool(t, r, "list", json.RawMessage(`{"command":"extension-tools","refresh":true}`))
			if err != nil || !strings.Contains(list, `{"schema":"mcp","host":"demo","method":"lookup"}`) {
				t.Fatalf("%s %v", list, err)
			}
			targets := []string{"demo"}
			if kind == "http" {
				targets = append(targets, strings.TrimPrefix(endpoint, "http://"))
			}
			if _, err := callTool(t, r, "use", json.RawMessage(`{"schema":"mcp","host":"demo","method":"lookup","payload":{"id":"wrong type"}}`)); err == nil || len(r.clients) != 0 {
				t.Fatal("expected validation before opening an MCP session")
			}
			for _, target := range targets {
				args := map[string]any{"schema": "mcp", "host": target, "method": "lookup", "payload": map[string]int{"id": 42}}
				if got, err := callTool(t, r, "use", args); err != nil || got != "id=42" {
					t.Fatal(got, err)
				}
				args["method"], args["payload"] = "get", "001 +&%#"
				if got, err := callTool(t, r, "use", args); err != nil || got != "001 +&%#" {
					t.Fatal(got, err)
				}
			}
			if len(r.clients) != 1 {
				t.Fatal("expected one shared MCP session")
			}
			got, err := callTool(t, r, "use", map[string]string{"uri": "mcp://demo/lookup?id=1"})
			if err != nil || got != "id=1" {
				t.Fatal(got, err)
			}
		})
	}
}
