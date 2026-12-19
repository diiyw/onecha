package host

import "testing"

func TestImageTouchCapture(t *testing.T) {
	defer PollImageTouches(0, 0, 0, 0)
	poll := func() []ImageTouch { return PollImageTouches(20, 50, 380, 500) }
	poll()
	if PostImageTouch(true, ImageTouch{Count: 1, X: 25, Y: 40}) || PostImageTouch(false, ImageTouch{Count: 1, X: 50, Y: 100}) {
		t.Fatal("captured gesture from outside image")
	}
	if !PostImageTouch(true, ImageTouch{Count: 1, X: 50, Y: 100}) || !PostImageTouch(false, ImageTouch{Count: 2, X: 0, Y: 0, X2: 400, Y2: 600}) {
		t.Fatal("lost image gesture")
	}
	if s := poll(); len(s) != 2 || s[1].X2 != 400 || s[1].Y2 != 600 {
		t.Fatal(s)
	}
	if !PostImageTouch(false, ImageTouch{}) || PostImageTouch(false, ImageTouch{Count: 1, X: 50, Y: 100}) {
		t.Fatal("release did not end capture")
	}
	if len(poll()) != 1 || len(poll()) != 0 {
		t.Fatal("events should be delivered once")
	}
}
