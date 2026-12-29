package chat

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWorkspaceToolRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	m := &Mod{store: &store{path: filepath.Join(home, "private", "settings.json")}}
	r := m.toolRuntime()
	defer r.close()
	dir := filepath.Join(home, "Documents", "Oneach")
	if len(r.fileRoots) != 1 || r.fileRoots[0] != dir {
		t.Fatal(r.fileRoots)
	}
	if _, err := callTool(t, r, "use", map[string]string{"uri": patchURI(gitHeader("report.md") + "new file mode 100644\n@@ -0,0 +1 @@\n+# 中文报告\n")}); err != nil {
		t.Fatal(err)
	}
	entries, err := listWorkspace(dir, ".")
	if err != nil || len(entries) != 1 || entries[0].Name() != "report.md" {
		t.Fatal(entries, err)
	}
	if _, err := callTool(t, r, "use", map[string]string{"uri": patchURI(gitHeader("../../private/settings.json") + "new file mode 100644\n")}); err == nil {
		t.Fatal("edited private settings")
	}
	if shellAvailable() && runtime.GOOS != "windows" {
		if _, err = callTool(t, r, "shell", map[string]string{"command": "mkdir sub; printf hi > shell.txt"}); err != nil {
			t.Fatal(err)
		}
		if _, err = callTool(t, r, "shell", map[string]string{"command": "printf ok > file.txt", "cwd": "sub"}); err != nil {
			t.Fatal(err)
		}
		for uri, want := range map[string]string{"fs://read?file=shell.txt": "hi", "fs://read?file=sub/file.txt": "ok"} {
			if got, err := callTool(t, r, "use", map[string]string{"uri": uri}); err != nil || got != want {
				t.Fatal(got, err)
			}
		}
	}
	m.settings.FileRoots = []string{t.TempDir(), dir}
	custom := m.toolRuntime()
	defer custom.close()
	root, err := m.workspaceDir()
	if err != nil || root != m.settings.FileRoots[0] || custom.fileRoots[0] != root || custom.fileRoots[1] != dir {
		t.Fatal(root, custom.fileRoots, err)
	}
}

func TestWorkspaceSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	m := &Mod{store: &store{path: filepath.Join(home, "private", "settings.json")}}
	r := m.toolRuntime()
	defer r.close()
	writeSkill := func(root, name, text string) {
		t.Helper()
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	workspace := filepath.Join(home, "Documents", "Oneach")
	writeSkill(filepath.Join(workspace, ".skills"), "review", "Default workspace")
	writeSkill(filepath.Join(workspace, "skills"), "ignored", "Missing dot")
	list, err := callTool(t, r, "list", map[string]string{"command": "extension-tools"})
	if err != nil || !strings.Contains(list, `{"schema":"skill","host":"review"}`) || strings.Contains(list, "ignored") {
		t.Fatal(list, err)
	}
	req := useRequest{Schema: "skill", Host: "review"}
	if got, err := callTool(t, r, "use", req); err != nil || got != "Default workspace" {
		t.Fatal(got, err)
	}

	custom := t.TempDir()
	m.settings.FileRoots = []string{custom, workspace}
	m.settings.Plugins = []Plugin{{Enabled: true, Skills: map[string]string{"review": "Plugin"}}}
	r2 := m.toolRuntime()
	defer r2.close()
	if got, err := callTool(t, r2, "use", req); err != nil || got != "Plugin" {
		t.Fatal(got, err)
	}
	writeSkill(filepath.Join(custom, ".skills"), "review", "Custom workspace")
	if got, err := callTool(t, r2, "use", req); err != nil || got != "Custom workspace" {
		t.Fatal(got, err)
	}
	writeSkill(filepath.Join(home, "private", "skills"), "review", "Settings")
	if got, err := callTool(t, r2, "use", req); err != nil || got != "Settings" {
		t.Fatal(got, err)
	}
}

func TestWorkspaceSkillsStayInWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require privileges")
	}
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "escape"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "escape", "SKILL.md"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, ".skills")); err != nil {
		t.Fatal(err)
	}
	r := (&Mod{settings: Settings{FileRoots: []string{dir}}}).toolRuntime()
	defer r.close()
	if _, ok := r.skills()["escape"]; ok {
		t.Fatal("discovered a skill outside the workspace")
	}
}

func TestDesktopWorkspaceAfterRename(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	m := &Mod{}
	for _, name := range []string{"Onecha", "Oneach"} {
		dir := filepath.Join(home, "Documents", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if got, err := m.workspaceDir(); err != nil || got != dir {
			t.Fatalf("workspaceDir() = %q, %v, want %q", got, err, dir)
		}
	}
}

func TestWorkspaceOperations(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"", "../out", "..", "/etc", "a/../../x", "a/..", "./x", "bad\x00name", "a\\b", ".oneach-tmp", ".onecha-tmp", filepath.Join(dir, "absolute")} {
		if path, err := workspaceTarget(".", name); err == nil {
			t.Fatalf("accepted %q as %q", name, path)
		}
	}
	if got, err := workspaceTarget("sub", "../notes.txt"); err != nil || got != "notes.txt" {
		t.Fatal(got, err)
	}
	if err := root.Mkdir("dir", 0700); err != nil {
		t.Fatal(err)
	}
	const source = "dir/data.bin"
	data := []byte{0, 1, 2, 0xff}
	if err := root.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := copyWorkspaceFile(root, root, source, "copy"); err != nil {
		t.Fatal(err)
	}
	if _, err := readWorkspacePreview(root, "copy"); err == nil {
		t.Fatal("binary accepted as text")
	}
	if err := copyWorkspaceFile(root, root, source, "copy"); err == nil {
		t.Fatal("overwrote file")
	}
	selected, _ := root.Lstat(source)
	if err := changeWorkspaceEntry(root, source, "copy", selected); err == nil {
		t.Fatal("renamed over existing file")
	}
	if got, err := root.ReadFile("copy"); err != nil || !bytes.Equal(got, data) {
		t.Fatal(got, err)
	}
	folder, _ := root.Lstat("dir")
	if err := changeWorkspaceEntry(root, "dir", "", folder); err == nil {
		t.Fatal("removed nonempty folder")
	}
	if err := root.WriteFile(source, []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := changeWorkspaceEntry(root, source, "", selected); err == nil {
		t.Fatal("deleted externally modified file")
	}
	if err := createWorkspaceFile(root, "failure", func(io.Writer) error { return io.ErrUnexpectedEOF }); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	if _, err := root.Stat("failure"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial file left behind")
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		if err := copyWorkspaceFile(root, root, source, "link/escaped"); err == nil {
			t.Fatal("escaped workspace")
		}
	}
	entries, err := listWorkspace(dir, ".")
	if err != nil || len(entries) != 2 || entries[0].Name() != "dir" || entries[1].Name() != "copy" {
		t.Fatal(entries, err)
	}
}

func TestWorkspaceImage(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := createWorkspaceFile(root, "wide.png", func(w io.Writer) error {
		return png.Encode(w, image.NewRGBA(image.Rect(0, 0, 3600, 900)))
	}); err != nil {
		t.Fatal(err)
	}
	preview, err := readWorkspacePreview(root, "wide.png")
	if err != nil {
		t.Fatal(err)
	}
	if !preview.moreDetail || preview.pixels.Bounds().Size() != image.Pt(2048, 512) {
		t.Fatal(preview.pixels.Bounds())
	}
	detail, err := readWorkspaceFileAtSize(root, "wide.png", 3072)
	if err != nil || detail.pixels.Bounds().Size() != image.Pt(3072, 768) {
		t.Fatal("expected higher resolution at the same aspect ratio", err)
	}
}
