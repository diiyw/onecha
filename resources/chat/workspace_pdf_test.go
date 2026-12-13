package chat

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspacePDF(t *testing.T) {
	var b bytes.Buffer
	source := "# 中文标题 Hello\n\n- **要点**\n- [x] Done\n\n> 引用\n\n| 项目 | 数量 |\n| --- | --- |\n| 测试 | 42 |\n\n" + strings.Repeat("正文段落\n\n", 60) + "最后一页\n"
	if err := markdownPDF(&b, source); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b.Bytes(), []byte("%PDF-")) || !bytes.Contains(b.Bytes(), []byte("%%EOF")) {
		t.Fatal("invalid pdf")
	}
	if _, err := exec.LookPath("pdftotext"); err != nil {
		return
	}
	path := filepath.Join(t.TempDir(), "test.pdf")
	if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("pdftotext", path, "-").CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	for _, word := range []string{"中文标题", "Hello", "要点", "引用", "Done", "测试", "42", "最后一页"} {
		if !strings.Contains(string(out), word) {
			t.Fatalf("missing %s: %s", word, out)
		}
	}
	if bytes.Count(out, []byte("\f")) < 2 {
		t.Fatal("expected multiple pages")
	}
}
