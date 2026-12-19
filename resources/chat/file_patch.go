package chat

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var hunkHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@(?: .*)?$`)

// A nonempty range starts at a 1-based line. An empty range names the
// number of lines preceding the insertion or deletion.
func hunkRange(start, count string) (int, int, error) {
	if count == "" {
		count = "1"
	}
	at, e1 := strconv.Atoi(start)
	n, e2 := strconv.Atoi(count)
	if n != 0 {
		at--
	}
	if e1 != nil || e2 != nil || at < 0 {
		return 0, 0, fmt.Errorf("补丁行号或行数无效")
	}
	return at, n, nil
}

// Empty source means creation, empty target means deletion. A rename can
// include content changes in the same Git section.
type filePatch struct {
	source, target, hunks string
}

func unquoteGitPath(s string) string {
	if strings.HasPrefix(s, "\"") {
		path, err := strconv.Unquote(s) // Git octal-escapes non-ASCII bytes.
		if err != nil {
			return ""
		}
		return path
	}
	return s
}

func localPatchPath(name string) (string, error) {
	local, err := filepath.Localize(name)
	if err != nil || strings.ContainsAny(name, "\\\r\n\x00") {
		return "", fmt.Errorf("无效的补丁相对路径 %q", name)
	}
	if clean, err := workspaceTarget(".", local); err != nil || clean != local {
		return "", fmt.Errorf("无效的补丁相对路径 %q", name)
	}
	return local, nil
}

func parseFilePatch(diff string) (filePatch, error) {
	// Consume only header lines here. CRs in the hunks are file content.
	take := func(prefix string) (string, bool) {
		rest, ok := strings.CutPrefix(diff, prefix)
		if !ok {
			return "", false
		}
		var line string
		line, diff, _ = strings.Cut(rest, "\n")
		return strings.TrimSuffix(line, "\r"), true
	}
	paths, ok := take("diff --git ")
	if !ok {
		return filePatch{}, fmt.Errorf("每个文件须以 diff --git a/旧路径 b/新路径 开头")
	}
	_, similarity := take("similarity index ")
	from, rename := take("rename from ")
	to, hasTo := take("rename to ")
	from, to = unquoteGitPath(from), unquoteGitPath(to)
	if rename != hasTo || similarity && !rename || rename && (from == "" || to == "" || from == to) {
		return filePatch{}, fmt.Errorf("无效的 Git 重命名文件头")
	}

	// Git does not quote spaces. Without a rename both sides have equal
	// length. For a rename the exact old path comes from "rename from".
	mid := len(paths) / 2
	if rename {
		mid = len("a/") + len(from)
	}
	if strings.HasPrefix(paths, "\"") {
		left, err := strconv.QuotedPrefix(paths)
		if err != nil {
			return filePatch{}, err
		}
		mid = len(left)
	}
	if mid >= len(paths) || paths[mid] != ' ' {
		return filePatch{}, fmt.Errorf("无效的 Git 路径：%s", paths)
	}
	oldPath := unquoteGitPath(paths[:mid])
	newPath := unquoteGitPath(paths[mid+1:])
	if !rename {
		from = strings.TrimPrefix(oldPath, "a/")
		to = from
	}
	if oldPath != "a/"+from || newPath != "b/"+to {
		return filePatch{}, fmt.Errorf("Git 补丁路径不一致：%s", paths)
	}
	source, err := localPatchPath(from)
	if err != nil {
		return filePatch{}, err
	}
	target, err := localPatchPath(to)
	if err != nil {
		return filePatch{}, err
	}

	newMode, create := take("new file mode ")
	oldMode, remove := take("deleted file mode ")
	if create && remove || rename && (create || remove) ||
		create && newMode != "100644" && newMode != "100755" ||
		remove && oldMode != "100644" && oldMode != "100755" {
		return filePatch{}, fmt.Errorf("不支持的文件模式：%s", paths)
	}
	take("index ")
	before, headers := take("--- ")
	if headers {
		after, ok := take("+++ ")
		before, _, _ = strings.Cut(before, "\t")
		after, _, _ = strings.Cut(after, "\t")
		before, after = unquoteGitPath(before), unquoteGitPath(after)
		if !rename && !create && !remove {
			create, remove = before == "/dev/null", after == "/dev/null"
		}
		if create {
			oldPath = "/dev/null"
		}
		if remove {
			newPath = "/dev/null"
		}
		if !ok || create && remove || before != oldPath || after != newPath {
			return filePatch{}, fmt.Errorf("补丁文件头与 Git 路径或操作不符：%s", paths)
		}
	}
	// Empty-file additions/deletions and pure renames have no hunks.
	if diff == "" && (headers || !create && !remove && !rename) {
		return filePatch{}, fmt.Errorf("%s 缺少 @@ 补丁块", paths)
	}
	if create {
		source = ""
	}
	if remove {
		target = ""
	}
	return filePatch{source: source, target: target, hunks: diff}, nil
}

const noNewlineMarker = `\ No newline at end of file`

// Apply hunks in order without seeking or fuzzy matching. Keep the original
// line endings and build the result in memory until all hunks have passed.
func applyHunks(original, diff string) (string, error) {
	var out strings.Builder
	oldPos, newPos := 0, 0
	for diff != "" {
		var header string
		header, diff, _ = strings.Cut(diff, "\n")
		m := hunkHeader.FindStringSubmatch(strings.TrimSuffix(header, "\r"))
		if m == nil {
			return "", fmt.Errorf("需要 unified diff，补丁块以 @@ -旧行号,行数 +新行号,行数 @@ 开头")
		}
		oldAt, oldCount, err := hunkRange(m[1], m[2])
		if err != nil {
			return "", err
		}
		newAt, newCount, err := hunkRange(m[3], m[4])
		if err != nil {
			return "", err
		}
		if oldAt < oldPos || oldAt-oldPos != newAt-newPos {
			return "", fmt.Errorf("补丁块重叠或新旧行号不一致：%s", header)
		}
		for oldPos < oldAt {
			line, rest, ok := strings.Cut(original, "\n")
			if !ok {
				return "", fmt.Errorf("补丁起点超出原文范围：%s", header)
			}
			out.WriteString(line)
			out.WriteByte('\n')
			original = rest
			oldPos++
			newPos++
		}

		changed := false
		for oldCount > 0 || newCount > 0 {
			var line string
			line, diff, _ = strings.Cut(diff, "\n")
			if line == "" || !strings.ContainsRune(" +-", rune(line[0])) {
				return "", fmt.Errorf("补丁行缺少前缀或行数不符：%s", header)
			}
			op, text := line[0], line[1:]
			newline := true
			if strings.HasPrefix(diff, noNewlineMarker) {
				marker, rest, _ := strings.Cut(diff, "\n")
				if strings.TrimSuffix(marker, "\r") != noNewlineMarker {
					return "", fmt.Errorf("补丁末行标记无效")
				}
				newline, diff = false, rest
			}
			if op != '+' {
				src, rest, hasLF := strings.Cut(original, "\n")
				if oldCount == 0 || original == "" || src != text || hasLF != newline {
					return "", fmt.Errorf("补丁与原文第 %d 行不符，请重新读取文件", oldPos+1)
				}
				original = rest
				oldCount--
				oldPos++
			}
			if op != '-' {
				if newCount == 0 || !newline && (newCount != 1 || oldCount != 0 || original != "" || diff != "") {
					return "", fmt.Errorf("补丁新行数或末行标记不符：%s", header)
				}
				if len(text) > maxResourceBytes-out.Len() {
					return "", fmt.Errorf("文件写入超过大小限制")
				}
				out.WriteString(text)
				if newline {
					out.WriteByte('\n')
				}
				newCount--
				newPos++
			}
			changed = changed || op != ' '
		}
		if !changed {
			return "", fmt.Errorf("补丁块没有修改：%s", header)
		}
	}
	if out.Len()+len(original) > maxResourceBytes {
		return "", fmt.Errorf("文件写入超过大小限制")
	}
	out.WriteString(original)
	return out.String(), nil
}
