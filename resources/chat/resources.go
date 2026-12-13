package chat

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
)

const maxResourceBytes = 1 << 20
const maxSkillBytes = 1 << 20
const editSavedPrefix = "已保存 "

// Each turn owns a snapshot and its MCP connections. Workers never read the UI's
// mutable settings or discovery maps.
type toolRuntime struct {
	tools                 map[string]tool
	commandNames          map[string]struct{}
	plugins               []Plugin
	status                map[string]string
	fileRoots, skillRoots []string
	workspaceErr          error
	clients               map[string]*mcpClient
	approve               func(context.Context, string) error
}

func (m *Mod) toolRuntime() *toolRuntime {
	r := &toolRuntime{
		tools: m.enabledTools(), commandNames: builtinCommandNames(), plugins: slices.Clone(m.settings.Plugins),
		status: make(map[string]string), clients: make(map[string]*mcpClient),
		fileRoots: slices.Clone(m.settings.FileRoots), skillRoots: slices.Clone(m.settings.SkillRoots),
	}
	if m.store != nil {
		r.skillRoots = append(r.skillRoots, filepath.Join(filepath.Dir(m.store.path), "skills"))
	}
	if dir, err := m.workspaceDir(); err != nil {
		r.fileRoots = nil
		r.workspaceErr = err
	} else if len(r.fileRoots) == 0 {
		r.fileRoots = []string{dir}
	} else {
		r.fileRoots[0] = dir
	}
	for i := range r.plugins {
		p := &r.plugins[i]
		if !p.Enabled {
			r.status[p.key()] = "已停用"
			continue
		}
		state := m.pluginDiscoveries[p.key()]
		if state.err != nil {
			r.status[p.key()] = state.err.Error()
		} else if state.cancel != nil {
			r.status[p.key()] = "发现中"
		}
		if err := r.registerPlugin(p); err != nil {
			r.status[p.key()] = err.Error()
		}
	}
	return r
}

func (r *toolRuntime) close() {
	for _, c := range r.clients {
		c.session.Close()
	}
}

type toolCaption struct {
	Key string `json:"key,omitempty"`
	Arg string `json:"arg,omitempty"`
}

func (c toolCaption) text(language uiLanguage) string {
	switch {
	case c.Key == "":
		return c.Arg
	case c.Key == "tool.request" && language.normalized() == chinese:
		return language.text(c.Key)
	case c.Arg != "":
		return language.text(c.Key, c.Arg)
	default:
		return language.text(c.Key)
	}
}

func (r *toolRuntime) toolLabel(entry tool, args json.RawMessage) toolCaption {
	if entry.Builtin == "list" {
		var input struct{ Refresh bool }
		if json.Unmarshal(args, &input) == nil && input.Refresh {
			return toolCaption{Key: "tool.refresh"}
		}
		return toolCaption{Key: "tool.list"}
	}
	if entry.Builtin != "use" {
		return toolDisplayName(entry)
	}
	var input struct{ URI string }
	if err := json.Unmarshal(args, &input); err != nil {
		return toolCaption{Key: "tool.resource"}
	}
	if u, err := url.Parse(input.URI); err == nil {
		switch u.Scheme {
		case "http", "https":
			return toolCaption{Key: "tool.request", Arg: strings.ToUpper(u.Scheme)}
		case "file":
			return toolCaption{Key: "tool.readFile"}
		case "skill":
			if u.Host != "" {
				return toolCaption{Key: "tool.skillNamed", Arg: u.Host}
			}
			return toolCaption{Key: "tool.skill"}
		case "mcp", "plugin":
			if target, err := r.lookup(u); err == nil {
				return toolDisplayName(target)
			}
			if u.Scheme == "mcp" {
				return toolCaption{Key: "tool.mcp"}
			}
			return toolCaption{Key: "tool.plugin"}
		}
	}
	return toolCaption{Key: "tool.resource"}
}

func toolDisplayName(entry tool) toolCaption {
	if entry.Plugin != nil {
		return toolCaption{Arg: entry.Plugin.Name + " · " + entry.Name}
	}
	if entry.Server != "" {
		return toolCaption{Arg: entry.Server + " · " + entry.Name}
	}
	return builtinToolCaption(entry.Name)
}

func builtinToolCaption(name string) toolCaption {
	switch name {
	case "shell":
		return toolCaption{Arg: "Shell"}
	case "edit":
		return toolCaption{Key: "tool.editFile"}
	case "use":
		return toolCaption{Key: "tool.resource"}
	default:
		return toolCaption{Arg: name}
	}
}

func (r *toolRuntime) use(ctx context.Context, uri string, flags map[string]string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", err
	}
	if u.User != nil {
		return "", fmt.Errorf("URL 不接受用户信息")
	}
	if u.Scheme != "http" && u.Scheme != "https" && len(flags) > 0 {
		return "", fmt.Errorf("请求选项只适用于 HTTP URL")
	}
	switch u.Scheme {
	case "file":
		return r.readFile(ctx, u)
	case "http", "https":
		if r.approve != nil {
			detail := uri
			if len(flags) > 0 {
				data, _ := json.MarshalIndent(flags, "", "  ")
				detail += "\n" + string(data)
			}
			if err := r.approve(ctx, detail); err != nil {
				return "", err
			}
		}
		return readHTTPResource(ctx, u, flags)
	case "skill":
		return r.readSkill(u)
	case "mcp", "plugin":
		t, err := r.lookup(u)
		if err != nil {
			return "", err
		}
		query, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return "", err
		}
		args, err := queryArguments(query, t.Schema)
		if err != nil {
			return "", err
		}
		return r.call(ctx, t, args)
	default:
		return "", fmt.Errorf("不支持的资源协议 %q", u.Scheme)
	}
}

func resourceOwner(owner string) string {
	if validAlias(owner) {
		return owner
	}
	digest := sha256.Sum256([]byte(owner))
	return fmt.Sprintf("server-%x", digest[:8])
}

func resourceURL(scheme, owner, name string) string {
	return (&url.URL{Scheme: scheme, Host: resourceOwner(owner), Path: "/" + name}).String()
}
func (r *toolRuntime) lookup(u *url.URL) (tool, error) {
	name := strings.TrimPrefix(u.Path, "/")
	var found *tool
	for _, entry := range r.tools {
		if entry.Builtin != "" || entry.Command != "" || entry.Name != name {
			continue
		}
		owner := entry.Server
		if entry.Plugin != nil {
			if u.Scheme != "plugin" {
				continue
			}
			owner = entry.Plugin.ID
			if strings.EqualFold(entry.Plugin.Name, u.Host) {
				owner = u.Host
			}
		} else if u.Scheme != "mcp" {
			continue
		}
		if !strings.EqualFold(owner, u.Host) && !strings.EqualFold(resourceOwner(owner), u.Host) {
			continue
		}
		if found != nil {
			return tool{}, fmt.Errorf("名称有冲突：%s", u)
		}
		found = &entry
	}
	if found == nil {
		return tool{}, fmt.Errorf("未找到工具 %s，请调用 list 查看可用工具", u)
	}
	return *found, nil
}

func (r *toolRuntime) call(ctx context.Context, t tool, args json.RawMessage) (string, error) {
	if !json.Valid(args) {
		return "", fmt.Errorf("工具参数需要 JSON")
	}
	switch t.Builtin {
	case "list":
		if err := validateArguments(t.Schema, args); err != nil {
			return "", err
		}
		var input struct{ Refresh bool }
		if err := json.Unmarshal(args, &input); err != nil {
			return "", err
		}
		if input.Refresh {
			r.refreshMCP(ctx)
		}
		return r.list(), ctx.Err()
	case "use":
		var input struct {
			URI, Method string
			Body        *string
			Headers     map[string]string
		}
		if err := json.Unmarshal(args, &input); err != nil {
			return "", err
		}
		flags := map[string]string{}
		if input.Method != "" {
			flags["method"] = input.Method
		}
		if input.Body != nil {
			flags["body"] = *input.Body
		}
		for k, v := range input.Headers {
			flags["header:"+k] = v
		}
		return r.use(ctx, input.URI, flags)
	case "edit":
		if err := validateArguments(t.Schema, args); err != nil {
			return "", err
		}
		var input struct {
			Path    string
			Changes []textChange
		}
		if err := json.Unmarshal(args, &input); err != nil {
			return "", err
		}
		if r.approve != nil {
			if err := r.approve(ctx, "edit "+string(args)); err != nil {
				return "", err
			}
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := editRootFile(r.fileRoots, input.Path, input.Changes); err != nil {
			return "", err
		}
		return editSavedPrefix + input.Path, nil
	case "shell":
		var input shellRequest
		if err := json.Unmarshal(args, &input); err != nil {
			return "", err
		}
		if r.approve != nil {
			if err := r.approve(ctx, "shell "+string(args)); err != nil {
				return "", err
			}
		}
		if r.workspaceErr != nil {
			return "", r.workspaceErr
		}
		return input.run(ctx, r.fileRoots)
	}
	if t.Plugin != nil {
		if r.approve != nil && t.Plugin.Script.privileged() {
			if err := r.approve(ctx, t.Plugin.Name+" / "+t.Name+" "+string(args)); err != nil {
				return "", err
			}
		}
		if err := validateArguments(t.Schema, args); err != nil {
			return "", err
		}
		if r.workspaceErr != nil && t.Plugin.Script.Permissions.Shell {
			return "", r.workspaceErr
		}
		return invokePlugin(ctx, t, r.fileRoots, args)
	}
	return callMCPTool(ctx, r.clients, t, args)
}

func validateArguments(schema, args json.RawMessage) error {
	if len(schema) == 0 {
		return nil
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(schema, &s); err != nil {
		return err
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		return err
	}
	var instance any
	if err = json.Unmarshal(args, &instance); err != nil {
		return err
	}
	return resolved.Validate(instance)
}

// Preserve strings such as "001". Use JSON only for a declared non-string
// type, or for an untyped parameter that happens to be valid JSON.
func queryArguments(values url.Values, schema json.RawMessage) (json.RawMessage, error) {
	var shape struct {
		Properties map[string]struct {
			Type  any
			Items struct{ Type any }
		}
	}
	if len(schema) > 0 {
		if err := json.Unmarshal(schema, &shape); err != nil {
			return nil, err
		}
	}
	convert := func(s string, typ any) any {
		if typ == "string" {
			return s
		}
		var value any
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		if json.Valid([]byte(s)) && dec.Decode(&value) == nil {
			return value
		}
		return s
	}
	args := map[string]any{}
	for key, vs := range values {
		prop := shape.Properties[key]
		if prop.Type == "array" && (len(vs) != 1 || !strings.HasPrefix(strings.TrimSpace(vs[0]), "[")) {
			items := make([]any, len(vs))
			for i, v := range vs {
				items[i] = convert(v, prop.Items.Type)
			}
			args[key] = items
		} else if len(vs) == 1 {
			args[key] = convert(vs[0], prop.Type)
		} else {
			return nil, fmt.Errorf("参数 %s 重复", key)
		}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	return raw, validateArguments(schema, raw)
}

func readHTTPResource(ctx context.Context, u *url.URL, flags map[string]string) (string, error) {
	method := strings.ToUpper(flags["method"])
	if method == "" {
		method = "GET"
	}
	if method != "GET" && method != "POST" {
		return "", fmt.Errorf("HTTP 方法需要 GET 或 POST")
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(flags["body"]))
	if err != nil {
		return "", err
	}
	for k, v := range flags {
		if header, ok := strings.CutPrefix(k, "header:"); ok {
			req.Header.Set(header, v)
		}
	}
	if method == "POST" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{Timeout: time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("重定向过多")
		}
		if len(via) > 0 && (req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme) {
			if req.Body != nil && req.Body != http.NoBody {
				return http.ErrUseLastResponse
			}
			req.Header = make(http.Header)
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResourceBytes+1))
	if err != nil {
		return "", err
	}
	var output strings.Builder
	fmt.Fprintf(&output, "%s %s\n", resp.Proto, resp.Status)
	if err := resp.Header.Write(&output); err != nil {
		return "", err
	}
	output.WriteString("\n")
	output.WriteString(formatResource(data))
	content := output.String()
	if resp.StatusCode/100 != 2 {
		return content, fmt.Errorf("HTTP %s", resp.Status)
	}
	return content, nil
}

func formatResource(data []byte) string {
	truncated := len(data) > maxResourceBytes
	if truncated {
		data = data[:maxResourceBytes]
	}
	text := string(data)
	if !utf8.Valid(data) || strings.IndexByte(text, 0) >= 0 {
		text = "base64: " + base64.StdEncoding.EncodeToString(data)
	}
	if truncated {
		text += "\n[内容已截断]"
	}
	return text
}

func (r *toolRuntime) list() string {
	var b strings.Builder
	b.WriteString("可调用的工具（函数名、说明和参数）\n")
	for _, name := range slices.Sorted(maps.Keys(r.tools)) {
		t := r.tools[name]
		description := t.Description
		if t.Server != "" {
			description = strings.TrimSpace(resourceURL("mcp", t.Server, t.Name) + " " + description)
		}
		fmt.Fprintf(&b, "- %s  %s  %s\n", name, description, t.Schema)
	}
	b.WriteString("\nMCP / 插件\n")
	for _, p := range r.plugins {
		fmt.Fprintf(&b, "- %s  %s\n", p.Name, r.status[p.key()])
	}
	b.WriteString("\n技能库\n")
	for _, name := range slices.Sorted(maps.Keys(r.skills())) {
		fmt.Fprintf(&b, "- skill://%s\n", name)
	}
	if mobileHost() {
		b.WriteString("\n当前平台的 MCP 连接使用 Streamable HTTP。")
	}
	if !shellAvailable() {
		b.WriteString("\n当前平台没有可用的本机 shell。")
	}
	return strings.TrimSpace(b.String())
}

func builtinCommandNames() map[string]struct{} {
	return map[string]struct{}{"list": {}, "use": {}, "shell": {}, "edit": {}}
}
