package chat

import (
	"bytes"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	_ "github.com/onix-engine/onix/images/webp"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
)

// Both the drawer and each new tool runtime resolve the same first file root.
// The Android DocumentsProvider publishes only files/workspace, never files/oneach.
func (m *Mod) workspaceDir() (string, error) {
	return m.projectDir(m.settings.ActiveProject)
}

func (m *Mod) defaultWorkspaceDir() (string, error) {
	if len(m.settings.FileRoots) > 0 {
		if strings.TrimSpace(m.settings.FileRoots[0]) == "" {
			return "", appError("workspace.invalid")
		}
		return filepath.Abs(m.settings.FileRoots[0])
	}
	var dir string
	if runtime.GOOS == "android" {
		if m.loadingDir || m.store == nil || !filepath.IsAbs(m.store.path) {
			return "", appError("history.directoryFailed")
		}
		dir = filepath.Join(filepath.Dir(filepath.Dir(m.store.path)), "workspace")
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if runtime.GOOS == "ios" {
			dir = filepath.Join(home, "Documents", "Workspace")
		} else {
			dir = appDirectory(filepath.Join(home, "Documents"), "Oneach", "Onecha")
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

func workspaceTemporary(name string) bool {
	return strings.HasPrefix(name, ".oneach-") || strings.HasPrefix(name, ".onecha-")
}

// Accept paths relative to the displayed directory, including ../ for moves.
func workspaceTarget(dir, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || filepath.IsAbs(name) || filepath.VolumeName(name) != "" ||
		strings.ContainsAny(name, "\x00\n\r") || strings.Contains(filepath.ToSlash(name), "\\") {
		return "", appError("workspace.invalid")
	}
	for _, part := range strings.Split(filepath.ToSlash(name), "/") {
		if part == "" || part == "." || workspaceTemporary(part) {
			return "", appError("workspace.invalid")
		}
	}
	path := filepath.Join(dir, name)
	if !filepath.IsLocal(path) || path == "." || filepath.Base(name) == ".." {
		return "", appError("workspace.invalid")
	}
	return path, nil
}

func listWorkspace(dir, path string) ([]os.FileInfo, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.Readdir(-1)
	if err != nil {
		return nil, err
	}
	entries = slices.DeleteFunc(entries, func(info os.FileInfo) bool {
		return (!info.IsDir() && !info.Mode().IsRegular()) || workspaceTemporary(info.Name())
	})
	slices.SortFunc(entries, func(a, b os.FileInfo) int {
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name(), b.Name())
	})
	return entries, nil
}

func sameWorkspaceEntry(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() &&
		a.ModTime().Equal(b.ModTime()) && a.Mode() == b.Mode()
}

// Mutations refer to the entry the user actually selected. A stale selection
// must not delete or rename a replacement written by the model or Files.
func changeWorkspaceEntry(root *os.Root, source, dest string, selected os.FileInfo) error {
	rootFileCommit.Lock()
	defer rootFileCommit.Unlock()
	current, err := root.Lstat(source)
	if err != nil {
		return err
	}
	if !sameWorkspaceEntry(current, selected) || (!current.Mode().IsRegular() && !current.IsDir()) || source == "." {
		return appError("workspace.changed")
	}
	if dest == "" {
		return root.Remove(source) // Only empty directories can be removed.
	}
	if _, err = root.Lstat(dest); err == nil {
		return appError("workspace.exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return root.Rename(source, dest)
}

// Copies, imports and exports are create-only, even for binary data.
func createWorkspaceFile(root *os.Root, path string, write func(io.Writer) error) error {
	// Serialize creation with the existence check and rename in changeWorkspaceEntry.
	rootFileCommit.Lock()
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	rootFileCommit.Unlock()
	if errors.Is(err, os.ErrExist) {
		return appError("workspace.exists")
	}
	if err != nil {
		return err
	}
	fInfo, _ := f.Stat()
	err = write(f)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		if current, statErr := root.Lstat(path); statErr == nil && os.SameFile(current, fInfo) {
			root.Remove(path)
		}
	}
	return err
}

func copyWorkspaceFile(from, to *os.Root, source, dest string) error {
	info, err := from.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return appError("workspace.invalid")
	}
	f, err := from.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	return createWorkspaceFile(to, dest, func(w io.Writer) error {
		_, err := io.Copy(w, f)
		return err
	})
}

type workspacePreview struct {
	info       os.FileInfo
	text       string
	html       string
	pixels     *image.RGBA
	renderErr  error
	moreDetail bool
}

func svgFile(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".svg")
}

func htmlFile(name string) bool {
	ext := filepath.Ext(name)
	return strings.EqualFold(ext, ".html") || strings.EqualFold(ext, ".htm")
}

func markdownFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".mdown":
		return true
	}
	return false
}

func readWorkspacePreview(root *os.Root, path string) (*workspacePreview, error) {
	p, err := readWorkspaceFile(root, path)
	if err != nil || p.pixels != nil {
		return p, err
	}
	switch {
	case htmlFile(path) && p.text != "":
		p.html, p.renderErr = workspaceHTML(root, filepath.Dir(path), p.text)
	case svgFile(path):
		// Keep malformed SVGs editable so the user can repair the source.
		p.pixels, p.renderErr = renderWorkspaceSVG(p.text, true)
		p.moreDetail = p.pixels != nil
	}
	return p, err
}

func readWorkspaceFile(root *os.Root, path string) (*workspacePreview, error) {
	return readWorkspaceFileAtSize(root, path, 2048)
}

func readWorkspaceFileAtSize(root *os.Root, path string, maxSide int) (*workspacePreview, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, appError("workspace.invalid")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	const maxImageBytes = 32 << 20
	if info.Size() > maxImageBytes {
		return nil, appError("workspace.tooLarge")
	}
	p := &workspacePreview{info: info}
	cfg, _, decodeErr := image.DecodeConfig(io.LimitReader(f, maxImageBytes))
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if decodeErr == nil {
		if err := p.decodeImage(io.LimitReader(f, maxImageBytes), cfg, maxSide); err != nil {
			return nil, err
		}
		return p, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxResourceBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResourceBytes {
		return nil, appError("workspace.tooLarge")
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nil, appError("workspace.noPreview")
	}
	p.text = string(data)
	return p, nil
}

func (p *workspacePreview) decodeImage(r io.Reader, cfg image.Config, maxSide int) error {
	w, h := cfg.Width, cfg.Height
	if w <= 0 || h <= 0 || w > 24_000_000/h {
		return appError("workspace.tooLarge")
	}
	src, _, err := image.Decode(r)
	if err != nil {
		return err
	}
	if side := max(w, h); side > maxSide {
		p.moreDetail = p.info != nil && maxSide < detailSide
		w, h = max(1, w*maxSide/side), max(1, h*maxSide/side)
	}
	p.pixels = image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(p.pixels, p.pixels.Bounds(), src, src.Bounds(), draw.Src, nil)
	return nil
}
