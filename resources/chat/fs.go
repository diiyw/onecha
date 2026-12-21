package chat

import (
	"context"
	"encoding/json"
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
	if u.Path != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("无效的 fs 地址")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, err
	}
	return validateFS(u.Host, q)
}

func (req useRequest) fsArguments() (url.Values, error) {
	if req.legacy != nil {
		return fsQuery(req.legacy)
	}
	q := url.Values{}
	if req.Method == "patch" {
		if req.Host != "" || len(req.Payload) == 0 || req.Payload[0] != '"' {
			return nil, fmt.Errorf("patch 需要用 payload 传入补丁原文，路径来自补丁，请省略 host")
		}
		var diff string
		if err := json.Unmarshal(req.Payload, &diff); err != nil {
			return nil, err
		}
		q.Set("diff", diff)
	} else {
		q.Set("file", req.Host)
		if req.Payload != nil {
			var fields map[string]string
			if err := json.Unmarshal(req.Payload, &fields); err != nil {
				return nil, fmt.Errorf("fs %s 需要字符串参数对象：%w", req.Method, err)
			}
			for k, v := range fields {
				q.Add(k, v)
			}
		}
	}
	return validateFS(req.Method, q)
}

func validateFS(method string, q url.Values) (url.Values, error) {
	op, ok := fsOperations[method]
	if !ok {
		return nil, fmt.Errorf("fs method 需要 stat、read、grep 或 patch")
	}
	for _, key := range op.required {
		if !q.Has(key) {
			return nil, fmt.Errorf("fs %s 缺少参数 %s", method, key)
		}
	}
	for key, values := range q {
		if !slices.Contains(op.required, key) && !(method == "read" && key == "lines") {
			return nil, fmt.Errorf("fs %s 不支持参数 %s", method, key)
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

func (r *toolRuntime) useFS(ctx context.Context, req useRequest) (string, error) {
	q, err := req.fsArguments()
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
	switch req.Method {
	case "stat":
		return statRootFile(ctx, r.fileRoots, path)
	case "read", "grep":
		return readRootFile(ctx, r.fileRoots, path, q.Get("lines"), q.Get("keyword"))
	case "patch":
		return r.applyGitPatch(ctx, q.Get("diff"))
	}
	return "", fmt.Errorf("无效的 fs 操作")
}
