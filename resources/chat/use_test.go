package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUseFilePayload(t *testing.T) {
	dir := t.TempDir()
	r := (&Mod{settings: Settings{FileRoots: []string{dir}}}).toolRuntime()
	const file = "测试 +&%#.txt"
	const data = "one\nC++ & #100%\n"
	if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method  string
		payload json.RawMessage
		want    string
	}{
		{"read", nil, data},
		{"read", json.RawMessage(`{"lines":"2,2"}`), "C++ & #100%\n"},
		{"grep", json.RawMessage(`{"keyword":"C++ & #100%"}`), "2: C++ & #100%"},
	} {
		got, err := callTool(t, r, "use", useRequest{Schema: "fs", Host: file, Method: tc.method, Payload: tc.payload})
		if err != nil || got != tc.want {
			t.Fatalf("%s: %q %v", tc.method, got, err)
		}
	}
	got, err := callTool(t, r, "use", useRequest{Schema: "fs", Host: file, Method: "stat"})
	if err != nil || !strings.Contains(got, `"totalLines":2`) {
		t.Fatal(got, err)
	}
	diff := gitHeader("a") + "new file mode 100644\n--- /dev/null\n+++ b/a\n@@ -0,0 +1 @@\n+C++ & %23#\n"
	var approval string
	r.approve = func(_ context.Context, detail string) error { approval = detail; return nil }
	if _, err := callTool(t, r, "use", patchRequest(diff)); err != nil || !strings.Contains(approval, diff) {
		t.Fatal(approval, err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "a")); err != nil || string(got) != "C++ & %23#\n" {
		t.Fatal(string(got), err)
	}
}

func TestUseHTTPPayload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		fmt.Fprintf(w, "%s %s %s %s", req.Method, req.URL, req.Header.Get("X-Test"), body)
	}))
	defer srv.Close()
	r := (&Mod{}).toolRuntime()
	host := strings.TrimPrefix(srv.URL, "http://") + "/api/v1?fixed=1"
	for _, tc := range []struct{ method, payload, want string }{
		{"", `{"tag":["a+b","& #"],"id":9007199254740993,"all":true}`, "GET /api/v1?fixed=1&all=true&id=9007199254740993&tag=a%2Bb&tag=%26+%23 test "},
		{"get", `"q=a%2Bb"`, "GET /api/v1?fixed=1&q=a%2Bb test "},
		{"post", `{"id":1,"arr":[false]}`, `POST /api/v1?fixed=1 test {"id":1,"arr":[false]}`},
		{"POST", `"raw +%&"`, "POST /api/v1?fixed=1 test raw +%&"},
	} {
		args := useRequest{Schema: "http", Host: host, Method: tc.method, Payload: json.RawMessage(tc.payload), Headers: map[string]string{"X-Test": "test"}}
		got, err := callTool(t, r, "use", args)
		if err != nil || !strings.HasSuffix(got, tc.want) {
			t.Errorf("%s: %q %v", tc.payload, got, err)
		}
	}
	r.approve = func(_ context.Context, detail string) error {
		if !strings.Contains(detail, srv.URL+"/api/v1?fixed=1&q=a%2Bb") {
			t.Error(detail)
		}
		return errToolDenied
	}
	if _, err := callTool(t, r, "use", useRequest{Schema: "http", Host: host, Payload: json.RawMessage(`{"q":"a+b"}`)}); err != errToolDenied {
		t.Fatal(err)
	}
}

func TestUseSchemaAndInvalidInputs(t *testing.T) {
	r := (&Mod{settings: Settings{FileRoots: []string{t.TempDir()}}}).toolRuntime()
	schema := r.tools["use"].Schema
	if err := validateArguments(schema, json.RawMessage(`{"schema":"mcp","host":"127.0.0.1:8080/mcp","method":"get","payload":"xxx"}`)); err != nil {
		t.Fatal(err)
	}
	if err := validateArguments(schema, json.RawMessage(`{"uri":"skill://review"}`)); err == nil {
		t.Fatal("legacy format advertised")
	}
	r.approve = func(context.Context, string) error { t.Fatal("invalid request reached approval"); return nil }
	for _, args := range []string{
		`{}`,
		`{"schema":"fs","method":"read","payload":{"file":"a"}}`,
		`{"schema":"fs","method":"stat","host":"." ,"payload":{"file":"b"}}`,
		`{"schema":"fs","method":"stat","host":"../"}`,
		`{"schema":"fs","method":"patch","host":"x","payload":"diff"}`,
		`{"schema":"fs","method":"grep","host":"a","payload":{}}`,
		`{"schema":"fs","method":"stat","host":".","headers":{"X":"y"}}`,
		`{"schema":"fs","method":"stat","host":".","uri":"fs://stat?file=."}`,
		`{"schema":"http","host":"https://example.com"}`,
		`{"schema":"http","host":"user@example.com"}`,
		`{"schema":"http","host":"localhost","path":"/api"}`,
		`{"schema":"http","host":"localhost","body":"old"}`,
		`{"schema":"http","host":"localhost","method":"delete"}`,
		`{"schema":"http","host":"localhost","payload":{"nested":{"a":1}}}`,
		`{"schema":"mcp","host":"127.0.0.1:8080/mcp","method":"get","payload":"xxx"}`,
	} {
		if _, err := callTool(t, r, "use", json.RawMessage(args)); err == nil {
			t.Error("accepted", args)
		}
	}
}
