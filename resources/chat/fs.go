package chat

import (
	"context"
	"fmt"
	"io"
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
	"stat":   {"tool.statFile", []string{"file"}},
	"read":   {"tool.readFile", []string{"file"}},
	"grep":   {"tool.grepFile", []string{"file", "keyword"}},
	"create": {"tool.createFile", []string{"file", "diff"}},
	"write":  {"tool.writeFile", []string{"file", "diff"}},
	"delete": {"tool.deleteFile", []string{"file"}},
	"move":   {"tool.moveFile", []string{"src", "dst"}},
}

func fsQuery(u *url.URL) (url.Values, error) {
	op, ok := fsOperations[u.Host]
	if !ok || u.Path != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("无效的 fs 操作，请使用 fs://stat、read、grep、create、write、delete 或 move")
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
		if key != "diff" && (value == "" || strings.ContainsAny(value, "\r\n")) {
			return nil, fmt.Errorf("参数 %s 不能为空或包含换行", key)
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
	case "move":
		path = q.Get("src")
	}

	root, name, err := rootedPath(r.fileRoots, path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	// Capture the entry before asking. The commit must still refer to this file.
	info, err := rootFileInfo(root, name)
	if err != nil {
		return "", err
	}
	if u.Host == "create" && info != nil {
		return "", appError("workspace.exists")
	}
	if u.Host != "create" && info == nil {
		return "", appError("workspace.missing")
	}

	var dest, updated string
	switch u.Host {
	case "move":
		target, rel, err := resolveFilePath(r.fileRoots, q.Get("dst"))
		if err != nil {
			return "", err
		}
		if target != root.Name() {
			return "", fmt.Errorf("只能在同一授权目录内移动文件")
		}
		dest = rel
	case "create", "write":
		var original string
		if info != nil {
			original, err = readPatchSource(root, name)
			if err != nil {
				return "", err
			}
		}
		updated, err = applyFilePatch(name, original, q.Get("diff"), u.Host == "create")
		if err != nil {
			return "", err
		}
	}
	if r.approve != nil {
		detail := "fs://" + u.Host
		for _, key := range fsOperations[u.Host].required {
			detail += "\n" + key + "=" + q.Get(key)
		}
		if err := r.approve(ctx, detail); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	switch u.Host {
	case "delete", "move":
		if err := changeWorkspaceEntry(root, name, dest, info); err != nil {
			return "", err
		}
		if u.Host == "move" {
			return fileMovedPrefix + q.Get("dst"), nil
		}
		return "已删除 " + path, nil
	case "create":
		err = createWorkspaceFile(root, name, func(w io.Writer) error {
			_, err := io.WriteString(w, updated)
			return err
		})
	case "write":
		err = replaceRootFile(root, name, updated, info)
	}
	if err != nil {
		return "", err
	}
	return fileSavedPrefix + path, nil
}
