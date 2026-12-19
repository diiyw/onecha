package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceLinksAfterCreate(t *testing.T) {
	m, transcript := newStreamingChat(t)
	dir := t.TempDir()
	m.settings.FileRoots = []string{dir}
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	r := m.toolRuntime()
	defer r.close()
	const name = "docs/总结 1.md"
	uri := patchURI(gitHeader(name) + "new file mode 100644\n@@ -0,0 +1 @@\n+# 成果\n" +
		gitHeader("second.md") + "new file mode 100644\n")
	args, _ := json.Marshal(map[string]string{"uri": uri})
	output, err := callTool(t, r, "use", json.RawMessage(args))
	if err != nil {
		t.Fatal(err)
	}
	chat := m.active
	caption := r.toolLabel(r.tools["use"], args)
	m.applyResult(workerResult{chat: chat, kind: "tool-start", activity: toolActivity{Caption: caption, Status: toolRunning}})
	m.applyResult(workerResult{chat: chat, kind: "tool-done", toolStatus: toolComplete, text: output})
	m.applyResult(workerResult{chat: chat, kind: "round-start"})
	// The plain-text paragraph is reused on each delta.
	for _, fragment := range []string{"已保存 docs/总", "结 1.md", "。"} {
		m.applyDelta(workerResult{chat: chat, text: fragment})
		m.renderAnswer(chat)
	}
	first := workspaceLinkPrefix + strconv.FormatUint(m.workspaceLinkID, 10)
	m.applyDelta(workerResult{chat: chat, text: "\n\n[查看](./docs/总结%201.md) 和 [源码](fs://read?file=docs/总结%201.md&lines=1,2)"})
	m.renderAnswer(chat)
	m.onClick("tool-group-toggle-0")
	m.onClick("tool-toggle-0")
	if err := m.context.Content().SyncHTML(); err != nil {
		t.Fatal(err)
	}
	s, err := transcript.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.FromSlash(name)
	if !strings.Contains(s, `data-workspace-path="second.md"`) || strings.Count(s, `data-workspace-path="`+path+`"`) != 4 {
		t.Fatalf("expected links in the tool result, prose and both Markdown links: %s", s)
	}
	v := m.answerView.parts[len(m.answerView.parts)-1]
	if got := m.messageText[v.row]; got != "已保存 "+name+"。\n\n查看 和 源码" {
		t.Fatalf("unexpected selection text %q", got)
	}
	// The first paragraph kept its link when the rest of the answer arrived.
	open := func() {
		t.Helper()
		m.onClick(first)
		if m.workspace == nil || m.workspace.dir != "docs" || !m.workspace.busy {
			t.Fatal("file did not open in its containing directory")
		}
		select {
		case result := <-m.results:
			m.applyResult(result)
		case <-time.After(3 * time.Second):
			t.Fatal("preview timed out")
		}
	}
	open()
	if p := m.workspace.preview; p == nil || p.text != "# 成果\n" {
		t.Fatalf("unexpected preview: %+v", p)
	}
	m.onClick("ws-back")
	if err := os.Remove(filepath.Join(dir, path)); err != nil {
		t.Fatal(err)
	}
	open()
	status, _ := m.context.Content().HTMLNode(m.context.Content().Root(), "ws-status")
	s, _ = status.Serialize()
	if m.workspace.preview != nil || !strings.Contains(s, m.tr("workspace.missing")) {
		t.Fatalf("missing file status: %s", s)
	}
	m.onClick("ws-back")
	if m.workspace != nil || m.drawerPage != drawerClosed {
		t.Fatal("back after a failed preview did not return to chat")
	}
}

func TestWorkspaceLinksOnlyForLocalFiles(t *testing.T) {
	m, transcript := newStreamingChat(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "workspace")
	m.settings.FileRoots = []string{dir, parent}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "notes.md"), filepath.Join(parent, "private.md")} {
		if err := os.WriteFile(path, []byte("text"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(parent, filepath.Join(dir, "outside")); err != nil {
			t.Fatal(err)
		}
	}
	m.active.Messages = []message{
		{Role: "user", Text: "查看 `notes.md`"},
		{Role: "assistant", Parts: []messagePart{
			{kind: partTool, tool: toolActivity{Caption: toolCaption{Key: "tool.writeFile"}, Status: toolComplete, Output: "已保存 notes.md"}},
			{kind: partText, text: "other/notes.md notes.md.bak mynotes.md\n\n" +
				"[`notes.md`](https://example.com/) \n\n```\nnotes.md\n```\n\n" +
				"[外部](../private.md) [越界](%2E%2E/private.md) [无效](other://notes.md) " +
				"[旧链接](file://notes.md) [删除](fs://delete?file=notes.md) [外部](fs://read?file=../private.md) " +
				"`outside/private.md` `missing.md` `" + filepath.Join(parent, "private.md") + "`"},
		}},
	}
	m.renderTranscript()
	s, err := transcript.Serialize()
	if err != nil || strings.Contains(s, "data-workspace-path") || !strings.Contains(s, `href="https://example.com/"`) {
		t.Fatalf("unexpected link in transcript: %s (%v)", s, err)
	}
}
