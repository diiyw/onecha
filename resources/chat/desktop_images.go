package chat

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

// Use the platform's installed image codecs for files Go cannot decode.
// Keep the conversion local and use a private output path.
func desktopImagePNG(path string) ([]byte, bool) {
	dir, err := os.MkdirTemp("", "oneach-image-*")
	if err != nil {
		return nil, false
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "image.png")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	size := strconv.Itoa(detailSide)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "png", "-Z", size, path, "--out", out)
	case "windows":
		// WPF's BitmapDecoder uses Windows Imaging Component (WIC).
		// Paths are passed as data, never interpolated into the script.
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", windowsImagePNG)
		cmd.Env = append(os.Environ(), "ONEACH_IMAGE_IN="+path, "ONEACH_IMAGE_OUT="+out, "ONEACH_IMAGE_SIDE="+size)
	default:
		cmd = exec.CommandContext(ctx, "gdk-pixbuf-thumbnailer", "-s", size, path, out)
	}
	if cmd.Run() != nil {
		return nil, false
	}
	data, err := readAttachment(out)
	return data, err == nil
}

const windowsImagePNG = `
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName PresentationCore
$src = [IO.File]::OpenRead($env:ONEACH_IMAGE_IN)
try {
    $decoder = [Windows.Media.Imaging.BitmapDecoder]::Create($src, 'IgnoreColorProfile', 'OnDemand')
    $frame = $decoder.Frames[0]
    $scale = [double]$env:ONEACH_IMAGE_SIDE / [Math]::Max($frame.PixelWidth, $frame.PixelHeight)
    if ($scale -lt 1) {
        $transform = [Windows.Media.ScaleTransform]::new($scale, $scale)
        $frame = [Windows.Media.Imaging.BitmapFrame]::Create([Windows.Media.Imaging.TransformedBitmap]::new($frame, $transform))
    }
    $encoder = [Windows.Media.Imaging.PngBitmapEncoder]::new()
    $encoder.Frames.Add($frame)
    $dst = [IO.File]::Create($env:ONEACH_IMAGE_OUT)
    try { $encoder.Save($dst) } finally { $dst.Dispose() }
} finally { $src.Dispose() }
`
