package host

import "sync"

// ImageTouch reports the touches still down after a native event. Count is
// zero on release and negative when the system cancels the gesture.
type ImageTouch struct {
	Count        int
	X, Y, X2, Y2 float32
}

// The engine exposes one pointer. Capture only gestures that start on the
// image, and pass their complete samples to the module on its next frame.
var imageInput struct {
	sync.Mutex
	x, y, width, height float32
	captured            bool
	pending             []ImageTouch
}

func PostImageTouch(start bool, sample ImageTouch) bool {
	q := &imageInput
	q.Lock()
	defer q.Unlock()
	if start {
		q.captured = sample.X >= q.x && sample.Y >= q.y && sample.X < q.x+q.width && sample.Y < q.y+q.height
	}
	if !q.captured {
		return false
	}
	q.pending = append(q.pending, sample)
	if sample.Count <= 0 {
		q.captured = false
	}
	return true
}

func PollImageTouches(x, y, width, height float32) []ImageTouch {
	q := &imageInput
	q.Lock()
	defer q.Unlock()
	q.x, q.y, q.width, q.height = x, y, width, height
	if width <= 0 || height <= 0 {
		q.captured = false
	}
	samples := q.pending
	q.pending = nil
	return samples
}
