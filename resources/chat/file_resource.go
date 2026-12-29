package chat

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

func resolveFilePath(roots []string, path string) (string, string, error) {
	if len(roots) == 0 || path == "" {
		return "", "", fmt.Errorf("缺少文件路径或文件根目录")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(roots[0], path)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	for _, dir := range roots {
		abs, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(abs, path)
		if err == nil && filepath.IsLocal(rel) {
			return abs, rel, nil
		}
	}
	return "", "", fmt.Errorf("文件位于允许目录之外：%s", path)
}

func rootedPath(roots []string, path string) (*os.Root, string, error) {
	dir, name, err := resolveFilePath(roots, path)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(dir)
	return root, name, err
}

func openRegularFile(root *os.Root, name string, info os.FileInfo) (*os.File, error) {
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("只能读取普通文件")
	}
	return root.Open(name)
}

func statRootFile(ctx context.Context, roots []string, path string) (string, error) {
	root, name, err := rootedPath(roots, path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Stat(name)
	if err != nil {
		return "", err
	}
	result := map[string]any{
		"file": path, "name": info.Name(), "modifiedAt": info.ModTime().UTC(), "mode": info.Mode().String(),
	}
	if info.IsDir() {
		result["type"] = "directory"
	} else {
		lines, err := countRootFileLines(ctx, root, name, info)
		if err != nil {
			return "", err
		}
		result["type"] = "file"
		result["size"] = info.Size()
		result["totalLines"] = lines
	}
	data, err := json.Marshal(result)
	return string(data), err
}

func countRootFileLines(ctx context.Context, root *os.Root, name string, info os.FileInfo) (int64, error) {
	f, err := openRegularFile(root, name, info)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	// Bound the scan to the initial size even if a log keeps growing.
	lines, err := countFileLines(ctx, io.LimitReader(f, info.Size()))
	if err != nil {
		return 0, err
	}
	current, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !sameWorkspaceEntry(info, current) {
		return 0, appError("workspace.changed")
	}
	return lines, nil
}

// Count LF separators without buffering individual lines, even for a file
// consisting of one long line. Match readLines for unterminated final lines.
func countFileLines(ctx context.Context, r io.Reader) (int64, error) {
	buf := make([]byte, 64<<10)
	var lines int64
	var unterminated bool
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := r.Read(buf)
		if n > 0 {
			lines += int64(bytes.Count(buf[:n], []byte{'\n'}))
			unterminated = buf[n-1] != '\n'
		}
		if err == io.EOF {
			if unterminated {
				lines++
			}
			return lines, ctx.Err()
		}
		if err != nil {
			return 0, err
		}
	}
}

func readRootFile(ctx context.Context, roots []string, path, lines, keyword string) (string, error) {
	root, name, err := rootedPath(roots, path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Stat(name)
	if err != nil {
		return "", err
	}
	f, err := openRegularFile(root, name, info)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if keyword != "" {
		return grepLines(ctx, f, keyword)
	}
	if lines != "" {
		left, right, ok := strings.Cut(lines, ",")
		start, e1 := strconv.ParseInt(left, 10, 64)
		end, e2 := strconv.ParseInt(right, 10, 64)
		if !ok || e1 != nil || e2 != nil || start < 1 || end < start {
			return "", fmt.Errorf("lines 需要起止行号，例如 lines=1,10（从 1 开始，含首尾）")
		}
		return readLines(ctx, f, start, end)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxResourceBytes+1))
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
				return "", fmt.Errorf("lines 起点超出文件范围")
			}
			return formatResource(out.Bytes()), nil
		default:
			return "", err
		}
	}
	return formatResource(out.Bytes()), nil
}

func grepLines(ctx context.Context, r io.Reader, keyword string) (string, error) {
	needle := []byte(keyword)
	reader := bufio.NewReaderSize(r, max(4096, len(needle)))
	var out bytes.Buffer
	var preview, window []byte
	matched := false
	for line := 1; ; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		part, err := reader.ReadSlice('\n')
		if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
			return "", err
		}
		// Keep only the printable prefix of a long line. Continue searching
		// the rest with enough overlap for matches spanning two buffers.
		preview = append(preview, part[:min(len(part), maxResourceBytes+1-len(preview))]...)
		if !matched {
			window = append(window, part...)
			matched = bytes.Contains(window, needle)
		}
		if err == bufio.ErrBufferFull {
			if !matched {
				overlap := len(needle) - 1
				copy(window, window[len(window)-overlap:])
				window = window[:overlap]
			}
			continue
		}
		if matched {
			if out.Len() != 0 {
				out.WriteByte('\n')
			}
			fmt.Fprintf(&out, "%d: ", line)
			out.Write(bytes.TrimSuffix(bytes.TrimSuffix(preview, []byte("\n")), []byte("\r")))
		}
		if err == io.EOF || out.Len() > maxResourceBytes {
			break
		}
		line++
		matched = false
		preview, window = preview[:0], window[:0]
	}
	if out.Len() == 0 {
		return "未找到匹配行", nil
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

func readPatchSource(root *os.Root, name string) (string, error) {
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxResourceBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxResourceBytes {
		return "", fmt.Errorf("待编辑文件超过大小限制")
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", fmt.Errorf("只能编辑 UTF-8 文本文件")
	}
	return string(data), nil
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
		return nil, fmt.Errorf("只能操作普通文件")
	}
	return info, nil
}

// Keep the snapshot check and rename together for concurrent writes in this process.
var rootFileCommit sync.Mutex

func stageRootFile(root *os.Root, name, text string, original os.FileInfo) (string, error) {
	if len(text) > maxResourceBytes {
		return "", fmt.Errorf("文件写入超过大小限制")
	}
	mode := os.FileMode(0600)
	if original != nil {
		mode = original.Mode().Perm()
	}
	tmp := filepath.Join(filepath.Dir(name), ".oneach-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(text)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		root.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

func checkRootFile(root *os.Root, name string, original os.FileInfo) error {
	current, err := rootFileInfo(root, name)
	if err != nil {
		return err
	}
	if (original != nil || current != nil) && !sameWorkspaceEntry(original, current) {
		return fmt.Errorf("文件已更改，请重新读取后再编辑")
	}
	return nil
}

func replaceRootFile(root *os.Root, name, text string, original os.FileInfo) error {
	tmp, err := stageRootFile(root, name, text, original)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	rootFileCommit.Lock()
	defer rootFileCommit.Unlock()
	if err := checkRootFile(root, name, original); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

type skillSource struct{ root, path, text string }

func collectSkills(found map[string]skillSource, dir, subdir string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	entries, _ := fs.ReadDir(root.FS(), subdir)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if _, ok := found[name]; ok {
			continue
		}
		path := filepath.Join(subdir, name, "SKILL.md")
		if info, err := root.Stat(path); err == nil && info.Mode().IsRegular() {
			found[name] = skillSource{root: dir, path: path}
		}
	}
}

func (r *toolRuntime) skills() map[string]skillSource {
	found := map[string]skillSource{}
	for _, dir := range r.skillRoots {
		collectSkills(found, dir, ".")
	}
	if len(r.fileRoots) > 0 {
		// Resolve .skills inside the workspace even when it is a symlink.
		collectSkills(found, r.fileRoots[0], ".skills")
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

func (r *toolRuntime) readSkill(name string) (string, error) {
	src, ok := r.skills()[name]
	if !ok {
		return "", fmt.Errorf("未找到技能 %s", name)
	}
	if src.root == "" {
		return src.text, nil
	}
	f, err := os.OpenInRoot(src.root, src.path)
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
