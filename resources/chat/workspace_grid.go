package chat

import (
	"context"
	"html"
	"image"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A generation belongs to exactly one listing, including its sort and filter.
// A stale thumbnail must never land in a reused row after a refresh.
type workspaceTiles struct {
	cancel context.CancelFunc
	next   int
}

func (m *Mod) clearWorkspaceTiles() {
	w := m.workspace
	if w == nil || w.tiles == nil {
		return
	}
	if w.tiles.cancel != nil {
		w.tiles.cancel()
	}
	for i := 0; i < w.tiles.next; i++ {
		m.images.forget("tile-" + strconv.Itoa(i))
	}
	w.tiles = nil
}

func (m *Mod) filterWorkspace(query string) {
	w := m.workspace
	if w == nil || w.marked != nil || w.busy || w.preview != nil || w.menuTrigger != "" || w.form != "" {
		return
	}
	w.cancelPress()
	m.clearWorkspaceTiles()
	m.node("ws-list").Clear()
	m.resetListScroll("ws-scroll")
	w.shown = 0
	w.query = query
	query = strings.ToLower(strings.TrimSpace(query))
	w.entries = nil
	for _, entry := range w.allEntries {
		if strings.Contains(strings.ToLower(entry.Name()), query) {
			w.entries = append(w.entries, entry)
		}
	}
	if m.filesRecent {
		slices.SortStableFunc(w.entries, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	}
	m.node("ws-empty").SetHidden(len(w.entries) > 0)
	title := "workspace.empty"
	if query != "" {
		title = "project.noFiles"
	}
	m.node("ws-empty-title").SetText(m.tr(title))
	m.node("ws-empty-hint").SetHidden(query != "")
	list := m.settings.WorkspaceList
	glyph, label := "project-list", "project.list"
	if list {
		glyph, label = "project-grid", "project.grid"
	}
	m.node("ws-view-icon").SetAttribute("src", iconPrefix+glyph)
	m.node("ws-view").SetAttribute("aria-label", m.tr(label))
	order := "project.byName"
	if m.filesRecent {
		order = "project.recent"
	}
	m.node("ws-order").SetText(m.tr(order))
	m.appendWorkspaceEntries()
}

func tileStyle(info os.FileInfo) string {
	if info.IsDir() {
		return "directory"
	}
	switch strings.ToLower(filepath.Ext(info.Name())) {
	case ".png", ".apng", ".jpg", ".jpeg", ".jpe", ".jfif", ".gif", ".bmp", ".webp", ".tiff", ".tif":
		return "picture"
	case ".md", ".markdown", ".mdown", ".txt", ".log":
		return "document"
	case ".html", ".htm", ".js", ".ts", ".go", ".py", ".json", ".css", ".xml", ".svg":
		return "code"
	case ".csv", ".tsv":
		return "table"
	case ".pdf":
		return "pdf"
	}
	return "other"
}

func (m *Mod) startWorkspaceTiles() {
	w := m.workspace
	if w == nil || m.settings.WorkspaceList || w.busy || w.fromChat || w.form != "" || w.preview != nil || w.shown == 0 {
		return
	}
	if w.tiles == nil {
		w.tiles = &workspaceTiles{}
	}
	tiles := w.tiles
	stop := min(w.shown, 80)
	if tiles.next >= stop {
		return
	}
	start := tiles.next
	tiles.next = stop
	ctx, cancel := context.WithCancel(context.Background())
	tiles.cancel = cancel
	entries := w.entries[start:stop]
	dir, rootPath := w.dir, w.root
	go func() {
		root, err := os.OpenRoot(rootPath)
		if err != nil {
			return
		}
		defer root.Close()
		for i, entry := range entries {
			if ctx.Err() != nil {
				return
			}
			select {
			case <-m.closed:
				return
			default:
			}
			path := filepath.Join(dir, entry.Name())
			style := tileStyle(entry)
			var pixels *image.RGBA
			var text string
			var colors []string
			switch style {
			case "picture":
				if entry.Size() > 8<<20 {
					continue
				}
				p, err := readWorkspaceFileAtSize(root, path, 360)
				if err != nil || p.pixels == nil {
					continue
				}
				pixels = p.pixels
			case "document", "table", "code":
				f, err := root.Open(path)
				if err != nil {
					continue
				}
				data, err := io.ReadAll(io.LimitReader(f, 384))
				if len(data) == 384 {
					for len(data) > 380 && !utf8.Valid(data) {
						data = data[:len(data)-1]
					}
				}
				f.Close()
				if err != nil || !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
					continue
				}
				text, colors = tileExcerpt(path, string(data))
				if text == "" && len(colors) == 0 {
					continue
				}
			default:
				continue
			}
			suffix := strconv.Itoa(start + i)
			m.submit(workerResult{kind: "file", fileDone: func() {
				if m.workspace != w || w.tiles != tiles {
					return
				}
				if pixels != nil {
					key := "tile-" + suffix
					m.images.setPreview(key, pixels)
					img := m.node("ws-glyph-" + suffix)
					img.SetAttribute("src", thumbPrefix+key)
					img.SetAttribute("class", "tile-image")
					m.refreshImageProvider()
				} else {
					preview := m.node("ws-excerpt-" + suffix)
					if len(colors) > 0 {
						preview.SetAttribute("class", "tile-swatches")
						for _, color := range colors {
							chip := m.template("tpl-swatch").Clone()
							chip.RemoveAttribute("id")
							chip.SetHidden(false)
							chip.SetAttribute("style", "background-color:"+color)
							preview.Append(chip)
						}
					} else {
						if htmlFile(path) {
							preview.SetAttribute("class", "tile-heading")
						}
						preview.SetText(text)
					}
					preview.SetHidden(false)
					m.node("ws-glyph-" + suffix).SetHidden(true)
				}
			}})
		}
	}()
}

// Cards only read a bounded prefix. Do not execute markup or fetch linked assets.
var tileHeading = regexp.MustCompile(`(?is)<(?:title|h1|h2)\b[^>]*>\s*([^<]+)`)
var tileColor = regexp.MustCompile(`(?i)#[0-9a-f]{6}\b`)

func tileExcerpt(path, body string) (string, []string) {
	if htmlFile(path) {
		if match := tileHeading.FindStringSubmatch(body); match != nil {
			return historyExcerpt(html.UnescapeString(match[1]), 24), nil
		}
		return "HTML", nil
	}
	if strings.EqualFold(filepath.Ext(path), ".css") {
		var colors []string
		for _, c := range tileColor.FindAllString(strings.ToLower(body), 24) {
			if !slices.Contains(colors, c) {
				colors = append(colors, c)
			}
			if len(colors) == 4 {
				break
			}
		}
		if len(colors) > 1 {
			return "", colors
		}
	}
	return historyExcerpt(strings.TrimLeft(body, "# "), 44), nil
}
