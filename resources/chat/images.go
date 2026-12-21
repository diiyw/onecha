package chat

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"slices"
	"strings"

	"github.com/go-icons/twemoji"
	"github.com/onix-engine/onix/graphics"
	onixsvg "github.com/onix-engine/onix/images/svg"
	"golang.org/x/image/draw"
)

// attachmentImages resolves `attachment://<id>` sources for the chat surface.
// Thumbnails are decoded on a background goroutine and uploaded lazily on the
// Onix thread, because texture creation must not race the module runtime.
type attachmentImages struct {
	previews map[string]*thumbnail
	emoji    map[string]*graphics.Texture
	logos    map[string]*graphics.Texture
	queue    []*thumbnail
	decoding bool
	submit   func(workerResult)
}

const thumbPrefix = "attachment://"
const emojiPrefix = "emoji://"
const logoPrefix = "provider://"

// User attachments occupy a 96 CSS pixel square. Generated images have
// larger previews and keep their entire frame.
const thumbnailSize = 96 * 4

type thumbnail struct {
	id      string
	contain bool
	data    []byte
	pixels  *image.RGBA
	texture *graphics.Texture
}

func newAttachmentImages(submit func(workerResult)) *attachmentImages {
	return &attachmentImages{
		previews: make(map[string]*thumbnail),
		emoji:    make(map[string]*graphics.Texture),
		logos:    make(map[string]*graphics.Texture),
		submit:   submit,
	}
}

func (m *Mod) providerLogo(provider string) string {
	if provider == "" {
		return ""
	}
	if _, cached := m.images.logos[provider]; !cached {
		m.images.logos[provider] = m.loadProviderLogo(provider)
	}
	if m.images.logos[provider] == nil {
		return ""
	}
	return logoPrefix + provider
}

func (m *Mod) loadProviderLogo(provider string) *graphics.Texture {
	file, err := m.context.OpenResource("provider_" + provider)
	if err != nil {
		return nil
	}
	defer file.Close()
	logo, err := png.Decode(file)
	if err != nil {
		return nil
	}
	// Keep four device pixels per CSS pixel for the 16px provider mark.
	pixels := image.NewRGBA(image.Rect(0, 0, 64, 64))
	draw.BiLinear.Scale(pixels, pixels.Bounds(), logo, logo.Bounds(), draw.Src, nil)
	return graphics.TextureFromOwnedImage(pixels, graphics.TextureOptions{
		Mipmap: true, Usage: graphics.ResourceUsageDefault,
	})
}

// ResolveHTMLImage implements htmlui.ImageProvider.
func (images *attachmentImages) ResolveHTMLImage(source string, width, height float32) (*graphics.Texture, bool) {
	if provider, ok := strings.CutPrefix(source, logoPrefix); ok {
		texture := images.logos[provider]
		return texture, texture != nil
	}
	if stem, ok := strings.CutPrefix(source, emojiPrefix); ok {
		if texture, cached := images.emoji[stem]; cached {
			return texture, texture != nil
		}
		markup, ok := twemoji.SVGByStem(stem)
		if !ok {
			return nil, false
		}
		// One texture per graphic can serve every inline font size.
		raster, err := onixsvg.RenderString(markup, onixsvg.Options{Width: 48, Height: 48})
		if err != nil {
			return nil, false
		}
		texture := graphics.TextureFromOwnedImage(raster, graphics.TextureOptions{
			SRGB: true, Mipmap: true, Usage: graphics.ResourceUsageDefault,
		})
		images.emoji[stem] = texture
		return texture, true
	}
	if strings.HasPrefix(source, iconPrefix) {
		return resolveIcon(source, width, height)
	}
	id, ok := strings.CutPrefix(source, thumbPrefix)
	if !ok {
		return nil, false
	}
	if preview := images.previews[id]; preview != nil {
		return preview.texture, true
	}
	return nil, true
}

func (images *attachmentImages) request(id string, data []byte, contain bool) {
	if _, known := images.previews[id]; known {
		return
	}
	preview := &thumbnail{id: id, data: data, contain: contain}
	images.previews[id] = preview
	images.queue = append(images.queue, preview)
	images.decodeNext()
}

// Only one original image is decoded at a time. The render thread owns the
// queue and textures. The worker hands back just the preview.
func (images *attachmentImages) decodeNext() {
	if images.decoding || len(images.queue) == 0 {
		return
	}
	preview := images.queue[0]
	images.queue[0] = nil
	images.queue = images.queue[1:]
	images.decoding = true
	data := preview.data
	preview.data = nil
	go func() {
		preview.pixels = decodeThumbnail(data, preview.contain)
		images.submit(workerResult{kind: "thumbnail", thumbnail: preview})
	}()
}

func decodeThumbnail(data []byte, contain bool) *image.RGBA {
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	bounds := source.Bounds()
	if contain {
		w, h := bounds.Dx(), bounds.Dy()
		if side := max(w, h); side > 768 {
			w, h = max(1, w*768/side), max(1, h*768/side)
		}
		preview := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.ApproxBiLinear.Scale(preview, preview.Bounds(), source, bounds, draw.Src, nil)
		return preview
	}
	side := min(bounds.Dx(), bounds.Dy())
	if side == 0 {
		return nil
	}
	start := bounds.Min.Add(image.Pt((bounds.Dx()-side)/2, (bounds.Dy()-side)/2))
	crop := image.Rectangle{Min: start, Max: start.Add(image.Pt(side, side))}
	size := min(side, thumbnailSize)
	preview := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.ApproxBiLinear.Scale(preview, preview.Bounds(), source, crop, draw.Src, nil)
	return preview
}

func (images *attachmentImages) setPreview(id string, pixels *image.RGBA) {
	images.previews[id] = &thumbnail{id: id, texture: graphics.TextureFromOwnedImage(pixels, graphics.TextureOptions{
		SRGB: true, Usage: graphics.ResourceUsageDefault,
	})}
}

func (images *attachmentImages) finish(preview *thumbnail) bool {
	images.decoding = false
	pixels := preview.pixels
	preview.pixels = nil
	updated := images.previews[preview.id] == preview && pixels != nil
	if updated {
		images.setPreview(preview.id, pixels)
	}
	images.decodeNext()
	return updated
}

func (images *attachmentImages) forget(id string) {
	if preview := images.previews[id]; preview != nil {
		images.queue = slices.DeleteFunc(images.queue, func(p *thumbnail) bool { return p == preview })
		preview.texture.Dispose()
		delete(images.previews, id)
	}
}

func (images *attachmentImages) clearThumbnails() {
	images.queue = nil
	for _, preview := range images.previews {
		preview.texture.Dispose()
	}
	clear(images.previews)
}
