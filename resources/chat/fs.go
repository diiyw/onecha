package chat

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	fileSavedPrefix = "已保存 "
	fileMovedPrefix = "已移动至 "
)

var fsOperations = map[string]struct {
	caption  string
	required []string
}{
	"stat":  {"tool.statFile", []string{"file"}},
	"read":  {"tool.readFile", []string{"file"}},
	"grep":  {"tool.grepFile", []string{"file", "keyword"}},
	"patch": {"tool.patchFiles", []string{"diff"}},
}

func fsQuery(u *url.URL) (url.Values, error) {
	op, ok := fsOperations[u.Host]
	if !ok || u.Path != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("无效的 fs 操作，请使用 fs://stat、read、grep 或 patch")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, err
	}
	for _, key := range op.required {
		if !q.Has(key) {
			return nil, fmt.Errorf("fs://%s 缺少参数 %s", u.Host, key)
		}
	}
	for key, values := range q {
		if !slices.Contains(op.required, key) && !(u.Host == "read" && key == "lines") {
			return nil, fmt.Errorf("fs://%s 不支持参数 %s", u.Host, key)
		}
		if len(values) != 1 {
			return nil, fmt.Errorf("参数 %s 重复", key)
		}
		value := values[0]
		if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("参数 %s 必须是无 NUL 字节的 UTF-8 文本", key)
		}
		if value == "" {
			return nil, fmt.Errorf("参数 %s 不能为空", key)
		}
		if key != "diff" && strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("参数 %s 不能包含换行", key)
		}
	}
	return q, nil
}

func (r *toolRuntime) useFS(ctx context.Context, u *url.URL) (string, error) {
	q, err := fsQuery(u)
	if err != nil {
		return "", err
	}
	if r.workspaceErr != nil {
		return "", r.workspaceErr
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path := q.Get("file")
	switch u.Host {
	case "stat":
		return statRootFile(ctx, r.fileRoots, path)
	case "read", "grep":
		return readRootFile(ctx, r.fileRoots, path, q.Get("lines"), q.Get("keyword"))
	case "patch":
		return r.applyGitPatch(ctx, q.Get("diff"))
	}
	return "", fmt.Errorf("无效的 fs 操作")
}
