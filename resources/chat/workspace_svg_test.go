package chat

import (
	"bytes"
	"image"
	"image/jpeg"
	"io"
	"os"
	"strings"
	"testing"
)

func TestWorkspaceSVG(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const source = `<?xml version="1.0"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 120" width="800" height="240">
  <style>.caption { font-size:36px; text-anchor:middle; fill:#e02020 } #blue { fill:#2040ee } tspan { fill:#000 }</style>
  <rect width="100%" height="8" fill="#008040"/>
  <g transform="translate(40,10)" class="caption">
    <text x="40%" y="40">中文<tspan id="blue">文字</tspan>
      <tspan x="40%" dy="1.3em" style="font-size:30px; fill:#e02020">SVG &amp; JPG</tspan>
    </text>
  </g>
  <rect x="190" y="15" width="20" height="45" fill="white"/>
</svg>`
	if err := root.WriteFile("图.SvG", []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readWorkspacePreview(root, "图.SvG")
	if err != nil {
		t.Fatal(err)
	}
	if p.renderErr != nil || p.pixels == nil || p.text != source {
		t.Fatal("missing preview or editable source", p.renderErr)
	}
	check := func(img image.Image) {
		t.Helper()
		if got := img.Bounds().Size(); got != image.Pt(800, 240) {
			t.Fatal(got)
		}
		var chinese, span, latin int
		for y := 0; y < 240; y++ {
			for x := 0; x < 800; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				switch {
				case y == 5 && g < 40000 && g > 25000 && r < 5000:
					continue
				case y == 5:
					t.Fatal("percentage-width shape missing at", x)
				case y > 40 && y < 110 && x > 385 && x < 415 || y > 225:
					if min(r, g, b) < 60000 {
						t.Fatal("expected white background or foreground", x, y)
					}
				case y > 30 && y < 110 && x > 250 && x < 380 && r > 40000 && b < 20000:
					chinese++
				case y > 30 && y < 110 && x > 420 && x < 550 && b > 40000 && r < 20000:
					span++
				case y > 140 && y < 208 && r > 40000 && b < 20000:
					latin++
				}
			}
		}
		if min(chinese, span, latin) < 500 {
			t.Fatal("expected visible text runs", chinese, span, latin)
		}
	}
	check(p.pixels)
	var buf bytes.Buffer
	if err := workspaceSVGToJPG(&buf, p.text); err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	check(img)
}

func TestWorkspaceSVGExportSize(t *testing.T) {
	const source = `<svg viewBox="0 0 4096 256"><text x="5" y="100">测试</text></svg>`
	p, err := renderWorkspaceSVG(source, true)
	if err != nil || p.Bounds().Size() != image.Pt(2048, 128) {
		t.Fatal("expected scaled preview", err)
	}
	var buf bytes.Buffer
	if err := workspaceSVGToJPG(&buf, source); err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(&buf)
	if err != nil || cfg.Width != 4096 || cfg.Height != 256 {
		t.Fatal(cfg, err)
	}
}

func TestWorkspaceInvalidSVG(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, source := range []string{
		`<svg><text>未完成`, `<html/>`, `<svg><path d="M0 0 Q1e25 10 1 1"/></svg>`, `<svg/><svg/>`, `<svg width="6000" height="6000"/>`,
		`<svg><text>` + strings.Repeat("图", 10000) + `</text></svg>`,
	} {
		if err := root.WriteFile("bad.svg", []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := readWorkspacePreview(root, "bad.svg")
		if err != nil || p.renderErr == nil || p.pixels != nil || p.text != source {
			t.Fatal("expected source fallback", err)
		}
		if err := workspaceSVGToJPG(io.Discard, source); err == nil {
			t.Fatal("exported invalid SVG")
		}
	}
}
