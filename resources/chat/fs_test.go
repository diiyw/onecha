package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func useURI(t *testing.T, r *toolRuntime, uri string) (string, error) {
	t.Helper()
	return callTool(t, r, "use", map[string]string{"uri": uri})
}

func patchRequest(diff string) useRequest {
	payload, _ := json.Marshal(diff)
	return useRequest{Schema: "fs", Method: "patch", Payload: payload}
}

func patchURI(diff string) string {
	return "fs://patch?diff=" + url.QueryEscape(diff)
}

func gitHeader(name string) string {
	return "diff --git a/" + name + " b/" + name + "\n"
}

func renamePatch(from, to string) string {
	return "diff --git a/" + from + " b/" + to + "\nsimilarity index 100%\nrename from " + from + "\nrename to " + to + "\n"
}

func TestFSProtocol(t *testing.T) {
	dir := t.TempDir()
	r := (&Mod{settings: Settings{FileRoots: []string{dir}}}).toolRuntime()
	defer r.close()
	if _, ok := r.tools["edit"]; ok {
		t.Fatal("edit is still advertised")
	}
	usage := r.tools["use"].Description
	if strings.Contains(usage+defaultSystemPrompt, "file://") || strings.Contains(usage, "oldText") {
		t.Fatal("obsolete file instructions")
	}
	for _, op := range []string{"stat", "read", "grep", "patch"} {
		if !strings.Contains(usage, `"method":"`+op+`"`) {
			t.Fatalf("missing %s from use description", op)
		}
	}
	for _, op := range []string{"create", "write", "move", "delete"} {
		if strings.Contains(usage+defaultSystemPrompt, `"method":"`+op+`"`) {
			t.Fatalf("obsolete command %s", op)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0700); err != nil {
		t.Fatal(err)
	}

	const name = "笔记 1.md"
	file := url.QueryEscape(name)
	// Git's quoted Chinese filenames, three zero-context hunks, CRLF and
	// a final line without a newline.
	const quotedHeader = `diff --git "a/\347\254\224\350\256\260 1.md" "b/\347\254\224\350\256\260 1.md"` + "\n"
	const create = quotedHeader + "new file mode 100644\nindex 0000000..b528adf\n--- /dev/null\n" +
		`+++ "b/\347\254\224\350\256\260 1.md"` + "\t\n@@ -0,0 +1,4 @@\n+alpha\r\n+beta\r\n+gamma\r\n+last\n\\ No newline at end of file\n"
	const patch = quotedHeader + "index b528adf..8a45463 100644\n" +
		`--- "a/\347\254\224\350\256\260 1.md"` + "\t\n" +
		`+++ "b/\347\254\224\350\256\260 1.md"` + "\t\n" +
		"@@ -0,0 +1 @@\n+first\r\n@@ -2 +3 @@ alpha\n-beta\r\n+new\r\n@@ -4 +5 @@ gamma\n-last\n\\ No newline at end of file\n+END\n\\ No newline at end of file\n"
	dest := "docs/笔记 +&%#.md"
	for _, tc := range []struct{ uri, want string }{
		{patchURI(create), "已保存 " + name},
		{"fs://read?file=" + file, "alpha\r\nbeta\r\ngamma\r\nlast"},
		{patchURI(patch), "已保存 " + name},
		{"fs://read?file=" + file, "first\r\nalpha\r\nnew\r\ngamma\r\nEND"},
		{patchURI(renamePatch(name, dest)), "已移动至 " + dest},
		{"fs://read?file=" + url.QueryEscape(dest) + "&lines=2,3", "alpha\r\nnew\r\n"},
		{"fs://grep?file=" + url.QueryEscape(dest) + "&keyword=a", "2: alpha\n4: gamma"},
		{patchURI(gitHeader(dest) + "deleted file mode 100644\n--- a/" + dest + "\t\n+++ /dev/null\n@@ -1,5 +0,0 @@\n-first\r\n-alpha\r\n-new\r\n-gamma\r\n-END\n\\ No newline at end of file\n"), "已删除 " + dest},
		{patchURI(gitHeader("a.txt") + "new file mode 100644\nindex 0000000..e69de29\n"), "已保存 a.txt"},
		{patchURI(gitHeader("a.txt") + "@@ -0,0 +1 @@\n+C++ & #100%\n"), "已保存 a.txt"},
		{"fs://grep?file=a.txt&keyword=C%2B%2B", "1: C++ & #100%"},
	} {
		if got, err := useURI(t, r, tc.uri); err != nil || got != tc.want {
			t.Fatalf("%s = %q, %v, want %q", tc.uri, got, err, tc.want)
		}
	}
	for _, path := range []string{name, dest} {
		if _, err := os.Stat(filepath.Join(dir, path)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("file %s after move/delete: %v", path, err)
		}
	}
}

func TestFSInvalidRequestsDoNotChangeFiles(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	r := (&Mod{settings: Settings{FileRoots: []string{dir, other}}}).toolRuntime()
	defer r.close()
	const original = "one\ntwo\nthree\n"
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
	}
	bad := []string{
		"fs://stat", "fs://stat?file=missing", "fs://stat?file=a&lines=1,2",
		"fs://stat?file=a&file=b", "fs://stat?file=" + url.QueryEscape(filepath.Join(filepath.Dir(dir), "outside")),
		"fs://read?file=", "fs://read/a", "fs://read?file=a&file=b", "fs://read?file=a%00",
		"fs://read?file=.", "fs://grep?file=.&keyword=one",
		"fs://patch", "fs://patch?diff=", "fs://patch?diff=bad%escape", "fs://patch?diff=%FF",
		"fs://patch?file=a&diff=bad", "fs://patch?diff=a&diff=b", "fs://patch?diff=%00", "fs://unknown?file=a",
		"fs://create?file=c&diff=", "fs://delete?file=a", "fs://move?src=a&dst=c", "fs://write?file=a&diff=",
		patchURI("@@ -1 +1 @@\n-one\n+new\n"), patchURI(renamePatch("a", "b")),
		patchURI(renamePatch("a", "../c")), patchURI(renamePatch("a", filepath.Join(other, "c"))),
		patchURI(gitHeader("c") + "@@ -0,0 +1 @@\n+new\n"),
		patchURI(gitHeader("a") + "new file mode 100644\n"),
		patchURI(gitHeader("a") + "deleted file mode 100644\n"),
		patchURI(gitHeader("a") + "--- a/a\n+++ /dev/null\n@@ -1 +0,0 @@\n-one\n"),
		patchURI("diff --git a/a b/b\n@@ -1 +1 @@\n-one\n+new\n"),
		patchURI(gitHeader("a") + "@@ -1 +1 @@\n-one\n+new\n" + gitHeader("a") + "@@ -1 +1 @@\n-new\n+again\n"),
	}
	for _, name := range []string{"missing/c", "../c", "sub/../c", ".oneach-c", ".onecha-c", "/c", ".", "a\\b"} {
		bad = append(bad, patchURI(gitHeader(name)+"new file mode 100644\n"))
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(other, filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		bad = append(bad, "fs://stat?file=link", patchURI(gitHeader("link/c")+"new file mode 100644\n"),
			patchURI(renamePatch("a", "link/c")), patchURI(renamePatch("link", "c")))
	}
	for _, diff := range []string{
		"", `[{"oldText":"one","newText":"x"}]`,
		"@@ -1 +1 @@\n-one\n+new\n@@ -3 +3 @@\n-wrong\n+changed\n",
		"@@ -1,2 +1 @@\n-one\n two\n@@ -2 +1 @@\n-two\n+new\n",
		"@@ -1 +1 @@\n-one\n+new\n@@ -2 +3 @@\n-two\n+changed\n",
		"@@ -1,2 +1,2 @@\n wrong\n-two\n+other\n", "@@ -0 +1 @@\n-one\n+new\n",
		"@@ -1 +1,2 @@\n-one\n+new\n", "@@ -1 +1 @@\n-one\n+new\n+extra\n",
		"--- a/b\n+++ b/b\n@@ -1 +1 @@\n-one\n+new\n",
		"@@ -1 +1 @@\n-one\n+new\n--- a/b\n+++ b/b\n@@ -1 +1 @@\n-one\n+new\n",
		"@@ -1 +1 @@\n-one\n+new\n\\ No newline at end of file\n",
		"@@ -1 +1 @@\n-one\n+" + strings.Repeat("a", maxResourceBytes),
	} {
		bad = append(bad, patchURI(gitHeader("a")+diff))
	}
	for _, uri := range bad {
		if _, err := useURI(t, r, uri); err == nil {
			t.Errorf("accepted %.120s", uri)
		}
	}
	for _, name := range []string{"a", "b"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != original {
			t.Fatalf("%s changed: %.100q, %v", name, got, err)
		}
	}
	for _, root := range []string{dir, other} {
		if _, err := os.Stat(filepath.Join(root, "c")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected file", root, err)
		}
	}
}

func TestFSApproval(t *testing.T) {
	dir := t.TempDir()
	r := (&Mod{settings: Settings{FileRoots: []string{dir}}}).toolRuntime()
	defer r.close()
	path := filepath.Join(dir, "a")
	if err := os.WriteFile(path, []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	patch := gitHeader("a") + "@@ -1 +1 @@\n-one\n+two\n" + gitHeader("b") + "new file mode 100644\n"
	approvals := 0
	r.approve = func(_ context.Context, detail string) error {
		approvals++
		if detail != "fs://patch\ndiff="+patch {
			t.Errorf("approval missing decoded diff: %q", detail)
		}
		return errToolDenied
	}
	for _, uri := range []string{"fs://stat?file=a", "fs://read?file=a", "fs://grep?file=a&keyword=one"} {
		if _, err := useURI(t, r, uri); err != nil {
			t.Fatal(err)
		}
	}
	write := patchURI(patch)
	if _, err := useURI(t, r, write); err != errToolDenied || approvals != 1 {
		t.Fatalf("approval count %d, err %v", approvals, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "one\n" {
		t.Fatal("denied write", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("denied creation", err)
	}
	r.approve = func(context.Context, string) error {
		return os.WriteFile(path, []byte("changed during approval\n"), 0600)
	}
	if _, err := useURI(t, r, write); err == nil {
		t.Fatal("stale write succeeded")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "changed during approval\n" {
		t.Fatal(string(got), err)
	}
}

func TestUnifiedFilePatch(t *testing.T) {
	for _, tc := range []struct {
		name, original, diff, want string
	}{
		{"context", "one\ntwo\nthree\n", "@@ -1,3 +1,4 @@\n one\n-two\n+TWO\n+\n three\n", "one\nTWO\n\nthree\n"},
		{"delete lines", "one\ntwo\nthree\n", "@@ -2,2 +1,0 @@\n-two\n-three\n", "one\n"},
		{"no final newline", "one\ntwo", "@@ -1,2 +1,2 @@\n-one\n+ONE\n two\n\\ No newline at end of file\n", "ONE\ntwo"},
		{"new file", "", "@@ -0,0 +1,2 @@\n+notes\n+draft\n", "notes\ndraft\n"},
		{"insertion", "a\nb\n", "@@ -1,0 +2 @@\n+new\n", "a\nnew\nb\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := applyHunks(tc.original, tc.diff)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestFSConcurrentWrite(t *testing.T) {
	dir := t.TempDir()
	r := (&Mod{settings: Settings{FileRoots: []string{dir}}}).toolRuntime()
	defer r.close()
	path := filepath.Join(dir, "a")
	if err := os.WriteFile(path, []byte("original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Both patches have read the same original before either can commit.
	ready := make(chan struct{}, 2)
	readyToCommit := make(chan struct{})
	r.approve = func(ctx context.Context, _ string) error {
		ready <- struct{}{}
		select {
		case <-readyToCommit:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	results := make(chan error, 2)
	for _, value := range []string{"one", "two"} {
		go func() {
			diff := gitHeader("a") + "@@ -1 +1 @@\n-original\n+" + value + "\n"
			_, err := r.use(t.Context(), patchRequest(diff))
			results <- err
		}()
	}
	for range 2 {
		select {
		case <-ready:
		case err := <-results:
			t.Fatal("write finished before approval", err)
		}
	}
	close(readyToCommit)
	err1, err2 := <-results, <-results
	if (err1 == nil) == (err2 == nil) {
		t.Fatalf("expected a single successful write, got %v and %v", err1, err2)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "one\n" && string(got) != "two\n" {
		t.Fatal(string(got), err)
	}
}

func TestFSGrepLongLines(t *testing.T) {
	long := strings.Repeat("x", maxResourceBytes+4095)
	got, err := grepLines(t.Context(), strings.NewReader(long+"\nfind\r\nfinish"), "fin")
	if err != nil || got != "2: find\n3: finish" {
		t.Fatalf("after long line: %.100q, %v", got, err)
	}
	got, err = grepLines(t.Context(), strings.NewReader(long+"find\n"), "find")
	if err != nil || !strings.HasPrefix(got, "1: x") || !strings.HasSuffix(got, "[内容已截断]") {
		t.Fatalf("match across buffers: %.100q, %v", got, err)
	}
}

func TestFSStat(t *testing.T) {
	dir := t.TempDir()
	r := (&Mod{settings: Settings{FileRoots: []string{dir}}}).toolRuntime()
	defer r.close()
	const name = "笔记 +.txt"
	path := filepath.Join(dir, name)
	for _, tc := range []struct {
		text  string
		lines int64
	}{
		{"", 0}, {"\n", 1}, {"a\n\n", 2}, {"中文\r\n第二行\r\n结尾", 3},
		{strings.Repeat("x", 2*maxResourceBytes), 1},
		{strings.Repeat("a\n", maxResourceBytes) + "last", maxResourceBytes + 1},
	} {
		if err := os.WriteFile(path, []byte(tc.text), 0600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		output, err := useURI(t, r, "fs://stat?file="+url.QueryEscape(name))
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			File, Name, Type, Mode string
			Size, TotalLines       int64
			ModifiedAt             time.Time
		}
		if err := json.Unmarshal([]byte(output), &got); err != nil {
			t.Fatal(err)
		}
		if got.File != name || got.Name != name || got.Type != "file" || got.Size != info.Size() || got.TotalLines != tc.lines ||
			!got.ModifiedAt.Equal(info.ModTime()) || got.Mode != info.Mode().String() {
			t.Errorf("stat for %d bytes, %d lines: %s", info.Size(), tc.lines, output)
		}
	}
}

func TestFSStatDirectory(t *testing.T) {
	dir := t.TempDir()
	r := (&Mod{settings: Settings{FileRoots: []string{dir}}}).toolRuntime()
	defer r.close()
	const subdir = "文档 +"
	if err := os.Mkdir(filepath.Join(dir, subdir), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".", subdir, filepath.Join(dir, subdir)} {
		info, err := os.Stat(filepath.Join(dir, filepath.Base(path)))
		if err != nil {
			t.Fatal(err)
		}
		output, err := useURI(t, r, "fs://stat?file="+url.QueryEscape(path))
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			File, Name, Type, Mode string
			ModifiedAt             time.Time
			Size, TotalLines       json.RawMessage
		}
		if err := json.Unmarshal([]byte(output), &got); err != nil {
			t.Fatal(err)
		}
		if got.File != path || got.Name != filepath.Base(path) || got.Type != "directory" ||
			!got.ModifiedAt.Equal(info.ModTime()) || got.Mode != info.Mode().String() ||
			got.Size != nil || got.TotalLines != nil {
			t.Errorf("stat for directory %q: %s", path, output)
		}
	}
}

func TestCountFileLinesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Cancel during the first read. No partial line count should escape.
	r := io.TeeReader(strings.NewReader(strings.Repeat("a\n", maxResourceBytes)), cancelOnWrite{cancel})
	if lines, err := countFileLines(ctx, r); !errors.Is(err, context.Canceled) || lines != 0 {
		t.Fatalf("canceled count = %d, %v", lines, err)
	}
}

type cancelOnWrite struct{ cancel context.CancelFunc }

func (w cancelOnWrite) Write(p []byte) (int, error) {
	w.cancel()
	return len(p), nil
}

func BenchmarkFSStat(b *testing.B) {
	for _, mib := range []int{1, 128} {
		b.Run(fmt.Sprintf("%dMiB", mib), func(b *testing.B) {
			dir := b.TempDir()
			f, err := os.Create(filepath.Join(dir, "report.txt"))
			if err != nil {
				b.Fatal(err)
			}
			block := strings.Repeat("0123456789abcde\n", 1<<16) // 1 MiB
			for range mib {
				if _, err := f.WriteString(block); err != nil {
					f.Close()
					b.Fatal(err)
				}
			}
			if err := f.Close(); err != nil {
				b.Fatal(err)
			}
			r := &toolRuntime{fileRoots: []string{dir}}
			b.SetBytes(int64(len(block) * mib))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := r.use(b.Context(), useRequest{Schema: "fs", Host: "report.txt", Method: "stat"}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
