package chat

import (
	"bytes"
	"image"
	"image/gif"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

func TestPickedImageFormats(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for _, tc := range []struct {
		name   string
		encode func(io.Writer) error
	}{
		{"picture.BMP", func(w io.Writer) error { return bmp.Encode(w, src) }},
		{"picture.without-known-extension", func(w io.Writer) error { return tiff.Encode(w, src, nil) }},
		{"actually-gif.jpg", func(w io.Writer) error { return gif.Encode(w, src, nil) }},
		{"vector.svg", func(w io.Writer) error {
			_, err := io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="8"><rect width="16" height="8" fill="red"/></svg>`)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var original bytes.Buffer
			if err := tc.encode(&original); err != nil {
				t.Fatal(err)
			}
			file, err := pickedAttachment(tc.name, original.Bytes(), false)
			if err != nil || !file.Image || file.Name != tc.name || decodeThumbnail(file.Data, false) == nil {
				t.Fatal("missing preview", file.Name, file.MIME, err)
			}
			if tc.name == "actually-gif.jpg" && (file.MIME != "image/gif" || !bytes.Equal(file.Data, original.Bytes())) {
				t.Fatal("chat GIF changed")
			}
			user := message{Role: "user", Text: "draw", Files: []attachment{file}}
			provider := ProviderConfig{Protocol: protocolOpenAI, BaseURL: "https://example.com", Model: "gpt-image-1"}
			if key := validateImagePrompt(provider.Model, user); key != "" {
				t.Fatal(key)
			}
			req, err := provider.imageRequest(t.Context(), "key", user)
			if err != nil {
				t.Fatal(err)
			}
			defer req.Body.Close()
			part, header, err := req.FormFile("image")
			if err != nil {
				t.Fatal(err)
			}
			defer part.Close()
			img, err := png.Decode(part)
			if err != nil || img.Bounds() != src.Bounds() || header.Header.Get("Content-Type") != "image/png" {
				t.Fatal("invalid reference image", err)
			}
			if user.Files[0].MIME != file.MIME || !bytes.Equal(user.Files[0].Data, file.Data) {
				t.Fatal("request modified draft")
			}
		})
	}
}

func TestPickedNonImage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := pickedAttachment(filepath.Join(dir, "fake.png"), []byte("invalid"), true); err == nil {
		t.Fatal("invalid image accepted")
	}
	file, err := pickedAttachment("notes.md", []byte("plain text"), false)
	if err != nil || file.Image || file.MIME != "text/plain" {
		t.Fatal(file, err)
	}
}

func TestSystemImageDecoder(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the Linux system decoder")
	}
	if _, err := exec.LookPath("gdk-pixbuf-thumbnailer"); err != nil {
		t.Skip("GdkPixbuf not installed")
	}
	// PPM isn't registered with Go's image package. Also exercise a path
	// with spaces and no extension.
	path := filepath.Join(t.TempDir(), "system image")
	data := []byte("P6\n2 1\n255\n\xff\x00\x00\x00\xff\x00")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := pickedAttachment(path, data, true)
	if err != nil || file.MIME != "image/png" || !file.Image {
		t.Fatal(file.MIME, err)
	}
	if _, err := png.Decode(bytes.NewReader(file.Data)); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
		t.Fatal("source file changed", err)
	}
}
