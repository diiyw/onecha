package chat

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"sync"

	"github.com/onix-engine/onix/graphics"
)

// attachmentImages resolves `attachment://<id>` sources for the chat surface.
// Thumbnails are decoded on a background goroutine and uploaded lazily on the
// Onix thread, because texture creation must not race the module runtime.
type attachmentImages struct {
	sync.Mutex
	textures map[string]*graphics.Texture
	decoded  map[string]image.Image
	pending  map[string]bool
	requests chan thumbnail
}

const thumbPrefix = "attachment://"

type thumbnail struct {
	id   string
	data []byte
}

func newAttachmentImages() *attachmentImages {
	images := &attachmentImages{
		textures: make(map[string]*graphics.Texture),
		decoded:  make(map[string]image.Image),
		pending:  make(map[string]bool),
		requests: make(chan thumbnail, 64),
	}
	go images.decodeLoop()
	return images
}

// ResolveHTMLImage implements htmlui.ImageProvider.
func (images *attachmentImages) ResolveHTMLImage(source string, width, height float32) (*graphics.Texture, bool) {
	if strings.HasPrefix(source, iconPrefix) {
		return resolveIcon(source, width, height)
	}
	if !strings.HasPrefix(source, thumbPrefix) {
		return nil, false
	}
	images.Lock()
	defer images.Unlock()
	return images.textures[strings.TrimPrefix(source, thumbPrefix)], true
}

// request schedules thumbnail decoding for one attachment. An unavailable
// result is cached as nil so the image is not requested again.
func (images *attachmentImages) request(id string, data []byte) {
	images.Lock()
	if _, known := images.textures[id]; known || images.pending[id] {
		images.Unlock()
		return
	}
	images.pending[id] = true
	images.Unlock()
	select {
	case images.requests <- thumbnail{id: id, data: data}:
	default:
	}
}

// ready reports decoded thumbnails so the caller can upload them on the Onix
// thread and refresh the surface.
func (images *attachmentImages) ready() map[string]image.Image {
	images.Lock()
	defer images.Unlock()
	if len(images.decoded) == 0 {
		return nil
	}
	out := images.decoded
	images.decoded = make(map[string]image.Image)
	return out
}

func (images *attachmentImages) decodeLoop() {
	for request := range images.requests {
		id := request.id
		decoded, _, err := image.Decode(bytes.NewReader(request.data))
		images.Lock()
		delete(images.pending, id)
		if err != nil {
			images.textures[id] = nil
		} else {
			images.decoded[id] = decoded
		}
		images.Unlock()
	}
}

// upload stores decoded thumbnails as textures. Call only on the Onix thread.
func (images *attachmentImages) upload(decoded map[string]image.Image) {
	images.Lock()
	defer images.Unlock()
	for id, source := range decoded {
		images.textures[id] = graphics.TextureFromImage(source, graphics.TextureOptions{
			SRGB: true, Usage: graphics.ResourceUsageDefault,
		})
	}
}

func (images *attachmentImages) forget(id string) {
	images.Lock()
	defer images.Unlock()
	delete(images.textures, id)
	delete(images.pending, id)
}
