package chat

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

func rootedPath(roots []string, path string) (*os.Root, string, error) {
	if len(roots) == 0 || path == "" {
		return nil, "", fmt.Errorf("缺少文件路径或文件根目录")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(roots[0], path)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	for _, dir := range roots {
		abs, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(abs, path)
		if err == nil && filepath.IsLocal(rel) {
			root, err := os.OpenRoot(abs)
			return root, rel, err
		}
	}
	return nil, "", fmt.Errorf("文件位于允许目录之外：%s", path)
}

func (r *toolRuntime) readFile(ctx context.Context, u *url.URL) (string, error) {
	path := filepath.FromSlash(u.Path)
	if u.Host != "" && u.Host != "localhost" {
		path = filepath.Join(u.Host, strings.TrimPrefix(path, string(filepath.Separator)))
	}
	if filepath.Separator == '\\' && strings.HasPrefix(path, "\\") && filepath.VolumeName(path[1:]) != "" {
		path = path[1:]
	}
	root, name, err := rootedPath(r.fileRoots, path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !stat.Mode().IsRegular() {
		return "", fmt.Errorf("只能读取普通文件")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", err
	}
	if len(q) > 1 {
		return "", fmt.Errorf("offset 和 line 只能选择一个")
	}
	var reader io.Reader = f
	for key, values := range q {
		if len(values) != 1 {
			return "", fmt.Errorf("范围参数重复")
		}
		left, right, ok := strings.Cut(values[0], "-")
		a, e1 := strconv.ParseInt(left, 10, 64)
		b, e2 := strconv.ParseInt(right, 10, 64)
		if !ok || e1 != nil || e2 != nil || a < 0 || b < a {
			return "", fmt.Errorf("范围无效：%s", values[0])
		}
		switch key {
		case "offset":
			if a > stat.Size() {
				return "", fmt.Errorf("offset 超出文件范围")
			}
			reader = io.NewSectionReader(f, a, b-a)
		case "line":
			if a < 1 {
				return "", fmt.Errorf("行号从 1 开始")
			}
			return readLines(ctx, f, a, b)
		default:
			return "", fmt.Errorf("未知文件范围 %s", key)
		}
	}
	data, err := io.ReadAll(io.LimitReader(reader, maxResourceBytes+1))
	if err != nil {
		return "", err
	}
	return formatResource(data), ctx.Err()
}

func readLines(ctx context.Context, r io.Reader, start, end int64) (string, error) {
	reader := bufio.NewReader(r)
	var out bytes.Buffer
	for line := int64(1); line <= end; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		part, err := reader.ReadSlice('\n')
		if line >= start {
			out.Write(part[:min(len(part), maxResourceBytes+1-out.Len())])
			if out.Len() > maxResourceBytes {
				break
			}
		}
		switch err {
		case nil:
			line++
		case bufio.ErrBufferFull:
			continue
		case io.EOF:
			if line < start || line == start && len(part) == 0 && out.Len() == 0 {
				return "", fmt.Errorf("line 起点超出文件范围")
			}
			return formatResource(out.Bytes()), nil
		default:
			return "", err
		}
	}
	return formatResource(out.Bytes()), nil
}

func writeRootFile(roots []string, path, text string) error {
	root, name, err := rootedPath(roots, path)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := rootFileInfo(root, name)
	if err != nil {
		return err
	}
	return replaceRootFile(root, name, text, info)
}

type textChange struct {
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

func editRootFile(roots []string, path string, changes []textChange) error {
	root, name, err := rootedPath(roots, path)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := rootFileInfo(root, name)
	if err != nil {
		return err
	}
	var original string
	if info != nil {
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(f, maxResourceBytes+1))
		f.Close()
		if err != nil {
			return err
		}
		if len(data) > maxResourceBytes {
			return fmt.Errorf("待编辑文件超过大小限制")
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return fmt.Errorf("只能编辑 UTF-8 文本文件")
		}
		original = string(data)
	}
	updated, err := applyTextChanges(original, changes)
	if err != nil {
		return err
	}
	if strings.IndexByte(updated, 0) >= 0 {
		return fmt.Errorf("替换结果不能包含 NUL 字节")
	}
	if info != nil && updated == original {
		return nil
	}
	return replaceRootFile(root, name, updated, info)
}

func applyTextChanges(original string, changes []textChange) (string, error) {
	if original == "" && len(changes) == 1 && changes[0].OldText == "" {
		return changes[0].NewText, nil
	}
	type replacement struct {
		start, end int
		text       string
	}
	replacements := make([]replacement, 0, len(changes))
	size := len(original)
	for i, change := range changes {
		if change.OldText == "" {
			return "", fmt.Errorf("第 %d 处修改的 oldText 只能在创建文件或编辑空文件时留空", i+1)
		}
		start := strings.Index(original, change.OldText)
		if start < 0 {
			return "", fmt.Errorf("第 %d 处修改找不到 oldText", i+1)
		}
		if strings.Contains(original[start+1:], change.OldText) {
			return "", fmt.Errorf("第 %d 处修改的 oldText 出现多次，请包含更多上下文", i+1)
		}
		end := start + len(change.OldText)
		replacements = append(replacements, replacement{start, end, change.NewText})
		size += len(change.NewText) - len(change.OldText)
	}
	if size > maxResourceBytes {
		return "", fmt.Errorf("文件写入超过大小限制")
	}
	slices.SortFunc(replacements, func(a, b replacement) int { return a.start - b.start })
	var updated strings.Builder
	end := 0
	for _, change := range replacements {
		if change.start < end {
			return "", fmt.Errorf("修改的范围互相重叠")
		}
		updated.WriteString(original[end:change.start])
		updated.WriteString(change.text)
		end = change.end
	}
	updated.WriteString(original[end:])
	return updated.String(), nil
}

func rootFileInfo(root *os.Root, name string) (os.FileInfo, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("只能编辑普通文件")
	}
	return info, nil
}

// Keep the snapshot check and rename together for concurrent writes in this process.
var rootFileCommit sync.Mutex

func replaceRootFile(root *os.Root, name, text string, original os.FileInfo) error {
	if len(text) > maxResourceBytes {
		return fmt.Errorf("文件写入超过大小限制")
	}
	mode := os.FileMode(0600)
	if original != nil {
		mode = original.Mode().Perm()
	}
	tmp := filepath.Join(filepath.Dir(name), ".onecha-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.WriteString(text)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	rootFileCommit.Lock()
	defer rootFileCommit.Unlock()
	current, err := rootFileInfo(root, name)
	if err != nil {
		return err
	}
	switch {
	case original == nil && current != nil, original != nil && current == nil:
		return fmt.Errorf("文件已更改，请重新读取后再编辑")
	case original != nil && (!os.SameFile(original, current) || original.Size() != current.Size() ||
		!original.ModTime().Equal(current.ModTime()) || original.Mode() != current.Mode()):
		return fmt.Errorf("文件已更改，请重新读取后再编辑")
	}
	return root.Rename(tmp, name)
}

type skillSource struct{ root, text string }

func (r *toolRuntime) skills() map[string]skillSource {
	found := map[string]skillSource{}
	for _, dir := range r.skillRoots {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if _, ok := found[name]; ok {
				continue
			}
			if info, err := os.Stat(filepath.Join(dir, name, "SKILL.md")); err == nil && info.Mode().IsRegular() {
				found[name] = skillSource{root: dir}
			}
		}
	}
	for _, p := range r.plugins {
		if p.Enabled {
			for name, text := range p.Skills {
				if _, ok := found[name]; !ok {
					found[name] = skillSource{text: text}
				}
			}
		}
	}
	return found
}
func (r *toolRuntime) readSkill(u *url.URL) (string, error) {
	if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		return "", fmt.Errorf("用法：skill://技能名")
	}
	src, ok := r.skills()[u.Host]
	if !ok {
		return "", fmt.Errorf("未找到技能 %s", u.Host)
	}
	if src.root == "" {
		return src.text, nil
	}
	f, err := os.OpenInRoot(src.root, filepath.Join(u.Host, "SKILL.md"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSkillBytes+1))
	if err != nil {
		return "", err
	}
	return formatResource(data), nil
}
