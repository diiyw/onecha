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

func patchPathMatches(header, prefix, name string) bool {
	path, _, _ := strings.Cut(header, "\t") // Optional timestamp.
	path = strings.TrimSuffix(path, "\r")
	if strings.HasPrefix(path, `"`) {
		unquoted, err := strconv.Unquote(path) // Git quotes non-ASCII paths.
		if err != nil {
			return false
		}
		path = unquoted
	}
	return path == name || path == prefix+name
}

func gitPathsMatch(paths, name string) bool {
	// Git leaves spaces unquoted. Compare the complete pair in that case.
	if !strings.HasPrefix(paths, `"`) {
		return paths == "a/"+name+" b/"+name || paths == name+" "+name
	}
	left, err := strconv.QuotedPrefix(paths)
	if err != nil {
		return false
	}
	right, ok := strings.CutPrefix(paths[len(left):], " ")
	return ok && patchPathMatches(left, "a/", name) && patchPathMatches(right, "b/", name)
}

// Headers are optional and never used to choose a filesystem path.
func patchBody(name, diff string, create bool) (string, error) {
	name = filepath.ToSlash(name)
	git := strings.HasPrefix(diff, "diff --git ")
	if git {
		paths, rest, _ := strings.Cut(strings.TrimPrefix(diff, "diff --git "), "\n")
		if !gitPathsMatch(strings.TrimSuffix(paths, "\r"), name) {
			return "", fmt.Errorf("补丁路径与目标文件 %s 不符", name)
		}
		diff = rest
	}
	newFile := create && strings.HasPrefix(diff, "new file mode 100")
	if newFile {
		_, diff, _ = strings.Cut(diff, "\n")
	}
	if strings.HasPrefix(diff, "index ") {
		_, diff, _ = strings.Cut(diff, "\n")
		if git && newFile && diff == "" {
			// Git emits no ---/+++ or hunks for a newly added empty file.
			return "", nil
		}
	}
	if strings.HasPrefix(diff, "--- ") {
		before, rest, _ := strings.Cut(diff, "\n")
		after, body, _ := strings.Cut(rest, "\n")
		validBefore := patchPathMatches(before[4:], "a/", name)
		if create {
			validBefore = strings.TrimSuffix(before[4:], "\r") == "/dev/null"
		}
		if !validBefore || !strings.HasPrefix(after, "+++ ") || !patchPathMatches(after[4:], "b/", name) {
			return "", fmt.Errorf("补丁文件头与操作或目标文件 %s 不符", name)
		}
		diff = body
	}
	if diff == "" {
		return "", fmt.Errorf("diff 缺少 @@ 补丁块")
	}
	return diff, nil
}

const noNewlineMarker = `\ No newline at end of file`

// Apply hunks in order without seeking or fuzzy matching. Keep the original
// line endings and build the result in memory until all hunks have passed.
func applyFilePatch(name, original, diff string, create bool) (string, error) {
	if create && diff == "" {
		return "", nil
	}
	diff, err := patchBody(name, diff, create)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	oldPos, newPos := 0, 0
	for diff != "" {
		var header string
		header, diff, _ = strings.Cut(diff, "\n")
		m := hunkHeader.FindStringSubmatch(strings.TrimSuffix(header, "\r"))
		if m == nil {
			return "", fmt.Errorf("需要单文件 unified diff，补丁块以 @@ -旧行号,行数 +新行号,行数 @@ 开头")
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
