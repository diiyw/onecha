package chat

import (
	"bytes"
	"encoding/base64"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/diiyw/onecha/resources/chat/host"
	"github.com/onix-engine/onix/window"
	"github.com/onix-engine/onix/window/filedialog"
)

func init() { filedialog.Register() }

func (m *Mod) workspaceRequest(kind host.Kind, path string, done func(host.Result)) {
	w := m.workspace
	if m.hostPoll != 0 || !host.Available() {
		m.workspaceStatus(m.tr("about.hostBusy"))
		return
	}
	w.busy = true
	m.hostPoll = host.Issue(kind, base64.StdEncoding.EncodeToString([]byte(path)))
	m.workspaceHost = func(result host.Result) {
		if m.workspace != w {
			return
		}
		w.busy = false
		if result.Err != nil {
			if result.Text == "cancelled" {
				return
			}
			if kind == host.KindExportFile && runtime.GOOS == "android" {
				m.workspaceStatus(m.tr("workspace.exportFailed", result.Err))
			} else {
				m.workspaceError(result.Err)
			}
			return
		}
		done(result)
	}
}

func (m *Mod) revealWorkspace() {
	w := m.workspace
	dir := filepath.Join(w.root, w.dir)
	if mobileHost() {
		if runtime.GOOS == "android" {
			dir = w.dir
		}
		m.workspaceRequest(host.KindOpenWorkspace, dir, func(host.Result) { m.browseWorkspace(w.dir) })
		return
	}
	command := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		command = "open"
	case "windows":
		command = "explorer.exe"
	}
	cmd := exec.Command(command, dir)
	if err := cmd.Start(); err != nil {
		m.workspaceError(err)
		return
	}
	go cmd.Wait()
}

func (m *Mod) importWorkspace() {
	dir := m.workspace.dir
	importFile := func(name string, data []byte, from string) {
		// Treat provider-supplied display names as untrusted leaf names.
		if filepath.Base(name) != name || name == ".." {
			m.workspaceError(appError("workspace.invalid"))
			return
		}
		dest, err := workspaceTarget(dir, name)
		if err != nil {
			m.workspaceError(err)
			return
		}
		m.workspaceJob(func(root *os.Root) error {
			if from != "" {
				source, err := os.OpenRoot(from)
				if err != nil {
					return err
				}
				defer source.Close()
				return copyWorkspaceFile(source, root, name, dest)
			}
			return createWorkspaceFile(root, dest, func(out io.Writer) error {
				_, err := io.Copy(out, bytes.NewReader(data))
				return err
			})
		}, func() {
			m.browseWorkspace(dir)
			m.workspaceStatus(m.tr("workspace.saved", name))
		})
	}
	if mobileHost() {
		m.workspaceRequest(host.KindPickFile, "", func(result host.Result) { importFile(result.Text, result.Data, "") })
		return
	}
	path, err := window.OpenFile(window.FileDialogOptions{Title: m.tr("workspace.import")})
	if err != nil {
		m.workspaceError(err)
	} else if path != "" {
		importFile(filepath.Base(path), nil, filepath.Dir(path))
	}
}

func (m *Mod) exportWorkspace(download bool) {
	w := m.workspace
	name := w.selected.Name()
	source := filepath.Join(w.dir, name)
	var dir string
	var err error
	if mobileHost() {
		// Export a private snapshot. A model or file manager may replace
		// the original while the user is choosing a destination.
		base := filepath.Dir(m.store.path)
		if err = os.MkdirAll(base, 0700); err == nil {
			dir, err = os.MkdirTemp(base, ".export-")
		}
	} else {
		dir, err = window.OpenFolder(window.FileDialogOptions{Title: m.tr("workspace.export")})
	}
	if err != nil {
		m.workspaceError(err)
		return
	}
	if dir == "" {
		return
	}
	m.workspaceJob(func(root *os.Root) (err error) {
		defer func() {
			if err != nil && mobileHost() {
				os.RemoveAll(dir)
			}
		}()
		out, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer out.Close()
		return copyWorkspaceFile(root, out, source, name)
	}, func() {
		saved := func(result host.Result) {
			m.browseWorkspace(w.dir)
			if download && result.Text != "" {
				name = result.Text
			}
			m.workspaceStatus(m.tr("workspace.exported", name))
		}
		if !mobileHost() {
			saved(host.Result{})
			return
		}
		kind := host.KindExportFile
		if download {
			kind = host.KindSaveDownload
		}
		m.workspaceRequest(kind, filepath.Join(dir, name), saved)
		if done := m.workspaceHost; done != nil {
			m.workspaceHost = func(result host.Result) {
				os.RemoveAll(dir)
				done(result)
			}
		} else {
			os.RemoveAll(dir)
		}
	})
}
