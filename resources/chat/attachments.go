package chat

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/diiyw/oneach/resources/chat/host"
	"github.com/onix-engine/onix/window"
)

func (m *Mod) pick(imageOnly bool) {
	chat := m.active
	if mobileHost() {
		if m.hostPoll != 0 {
			return
		}
		kind := host.KindPickFile
		if imageOnly {
			kind = host.KindPickImage
		}
		// Workspace imports also use KindPickFile and must stay byte-exact.
		m.hostPoll = host.Issue(kind, "chat")
		m.hostDone = func(result host.Result) {
			if result.Err != nil && result.Text == "cancelled" {
				return
			}
			go m.preparePick(chat, result.Text, result.Data, result.Err, imageOnly)
		}
		return
	}
	title := m.tr("attachment.file")
	if imageOnly {
		title = m.tr("attachment.image")
		if m.settings.activeProvider().imageMode() {
			title = m.tr("image.addReference")
		}
	}
	// The native dialog only accepts literal extensions. Let the decoders
	// decide so aliases, extensionless files and OS-installed codecs work.
	path, err := window.OpenFile(window.FileDialogOptions{Title: title})
	if err != nil {
		m.appendSystem(m.tr("chat.failed", err))
	} else if path != "" {
		go func() {
			data, err := readAttachment(path)
			m.preparePick(chat, path, data, err, imageOnly)
		}()
	}
}

func readAttachment(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxGeneratedBytes+1))
}

// Run decoding and conversion outside the UI thread. Only the final attachment
// is shared with the composer, history, viewer and model requests.
func (m *Mod) preparePick(chat *conversation, path string, data []byte, err error, imageOnly bool) {
	var file attachment
	if err == nil {
		file, err = pickedAttachment(path, data, imageOnly)
	}
	m.submit(workerResult{kind: "file", fileDone: func() {
		if chat.deleted {
			return
		}
		if err != nil {
			m.chatNotice(chat, m.settings.Language.errorText(err))
			return
		}
		m.attachFile(chat, file)
	}})
}

func pickedAttachment(path string, data []byte, imageOnly bool) (attachment, error) {
	file := attachment{Name: filepath.Base(path), Data: data}
	if len(data) > maxGeneratedBytes {
		return file, appError("image.tooLarge")
	}
	encoded, kind, err := chatImageData(data, true)
	if err != nil && !mobileHost() {
		// A system codec can also downsample photos too large for a full
		// in-memory decode. Skip non-image documents in the file picker.
		ext := strings.ToLower(filepath.Ext(path))
		if imageOnly || strings.HasPrefix(mime.TypeByExtension(ext), "image/") || ext == "" {
			if converted, ok := desktopImagePNG(path); ok {
				encoded, kind, err = chatImageData(converted, true)
			}
		}
	}
	if err == image.ErrFormat && !imageOnly {
		file.MIME = "application/octet-stream"
		switch strings.ToLower(filepath.Ext(path)) {
		case ".txt", ".md", ".json", ".csv", ".log", ".go", ".py", ".js", ".ts", ".html", ".css", ".xml", ".yaml", ".yml":
			file.MIME = "text/plain"
		default:
			if json.Valid(data) {
				file.MIME = "text/plain"
			}
		}
		return file, nil
	}
	if err == image.ErrFormat {
		return file, appError("attachment.invalidImage")
	}
	if err != nil {
		return file, err
	}
	file.Image, file.MIME, file.Data = true, kind, encoded
	return file, nil
}

// Preserve formats the API accepts. Convert other registered image formats
// and SVG to PNG, keeping the original display name and local file untouched.
func chatImageData(data []byte, allowGIF bool) ([]byte, string, error) {
	if len(data) > maxGeneratedBytes {
		return nil, "", appError("image.tooLarge")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	var pixels image.Image
	if err == nil {
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 24_000_000/cfg.Height {
			return nil, "", appError("image.tooLarge")
		}
		if format == "png" || format == "jpeg" || format == "webp" || allowGIF && format == "gif" {
			return data, "image/" + format, nil
		}
		var preview workspacePreview
		err = preview.decodeImage(bytes.NewReader(data), cfg, detailSide)
		pixels = preview.pixels
	} else if bytes.Contains(data, []byte("<svg")) {
		pixels, err = rasterizeWorkspaceSVG(string(data), 0, detailSide)
	}
	if err != nil {
		return nil, "", image.ErrFormat
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, pixels); err != nil {
		return nil, "", err
	}
	if buf.Len() > maxGeneratedBytes {
		return nil, "", appError("image.tooLarge")
	}
	return buf.Bytes(), "image/png", nil
}
