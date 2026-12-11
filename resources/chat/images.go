package chat

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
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
	queue    []*thumbnail
	decoding bool
	submit   func(workerResult)
}

const thumbPrefix = "attachment://"
const emojiPrefix = "emoji://"

// The largest preview is a 96 CSS pixel square. Keep up to four device
// pixels per CSS pixel for high-density displays.
const thumbnailSize = 96 * 4

type thumbnail struct {
	id      string
	data    []byte
	pixels  *image.RGBA
	texture *graphics.Texture
}

func newAttachmentImages(submit func(workerResult)) *attachmentImages {
	return &attachmentImages{
		previews: make(map[string]*thumbnail),
		emoji:    make(map[string]*graphics.Texture),
		submit:   submit,
	}
}

// ResolveHTMLImage implements htmlui.ImageProvider.
func (images *attachmentImages) ResolveHTMLImage(source string, width, height float32) (*graphics.Texture, bool) {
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
		texture := graphics.TextureFromOwnedNRGBA(raster, graphics.TextureOptions{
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

func (images *attachmentImages) request(id string, data []byte) {
	if _, known := images.previews[id]; known {
		return
	}
	preview := &thumbnail{id: id, data: data}
	images.previews[id] = preview
	images.queue = append(images.queue, preview)
	images.decodeNext()
}

// Only one original image is decoded at a time. The render thread owns the
// queue and textures. The worker hands back just the cropped preview.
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
		preview.pixels = decodeThumbnail(data)
		images.submit(workerResult{kind: "thumbnail", thumbnail: preview})
	}()
}

func decodeThumbnail(data []byte) *image.RGBA {
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	// Both the composer and transcript use centered, square object-fit: cover.
	bounds := source.Bounds()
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

func (images *attachmentImages) finish(preview *thumbnail) bool {
	images.decoding = false
	pixels := preview.pixels
	preview.pixels = nil
	updated := images.previews[preview.id] == preview && pixels != nil
	if updated {
		preview.texture = graphics.TextureFromOwnedImage(pixels, graphics.TextureOptions{
			SRGB: true, Usage: graphics.ResourceUsageDefault,
		})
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
