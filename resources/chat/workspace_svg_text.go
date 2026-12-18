package chat

import (
	"encoding/xml"
	"math"
	"strconv"
	"strings"
	"sync"

	onixsvg "github.com/onix-engine/onix/images/svg"
	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

var svgFont = sync.OnceValues(func() (*sfnt.Font, error) {
	return sfnt.Parse(workspaceFont)
})

type svgTextStyle struct {
	size, spacing    float64
	anchor, baseline string
}

func (s svgTextStyle) derive(t xml.StartElement) svgTextStyle {
	var inline, size, spacing string
	property := func(key, value string) {
		switch key {
		case "style":
			inline = value
		case "font-size":
			size = value
		case "letter-spacing":
			spacing = value
		case "text-anchor":
			s.anchor = value
		case "dominant-baseline", "alignment-baseline":
			s.baseline = value
		}
	}
	for _, a := range t.Attr {
		property(a.Name.Local, a.Value)
	}
	for declaration := range strings.SplitSeq(inline, ";") {
		if k, v, ok := strings.Cut(declaration, ":"); ok {
			property(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	if size != "" {
		s.size = svgLength(size, s.size, s.size, s.size)
	}
	if spacing != "" {
		s.spacing = svgLength(spacing, s.size, s.size, s.spacing)
	}
	return s
}

// Turn text into paths in document order, so fills, transforms, clipping and
// later overlapping shapes work exactly as they do for other SVG geometry.
type svgRenderer struct {
	viewport onixsvg.Rect
	sheet    svgStylesheet
	buf      sfnt.Buffer
	segments int
	x, y     float64
}

func (l *svgRenderer) outline(d *xml.Decoder, e *xml.Encoder, start xml.StartElement, style svgTextStyle) error {
	l.x, l.y = 0, 0
	var tokens []xml.Token
	var styles []svgTextStyle
	var anchor string
	var origin float64
	var paths []xml.StartElement
	// A single anchor applies to all inline spans up to the next absolute position.
	align := func() {
		offset := origin - l.x
		switch anchor {
		case "middle":
			offset /= 2
		case "end":
		default:
			return
		}
		for _, path := range paths {
			path.Attr[1].Value = "translate(" + svgNumber(offset) + " 0)"
		}
	}
	space := false
	group := xml.Name{Local: "g"}
	begin := func(t xml.StartElement, s svgTextStyle) {
		var x, y, dx, dy string
		for _, a := range t.Attr {
			switch a.Name.Local {
			case "x":
				x = a.Value
			case "y":
				y = a.Value
			case "dx":
				dx = a.Value
			case "dy":
				dy = a.Value
			}
		}
		if len(styles) == 0 || x != "" || y != "" {
			align()
			paths = nil
			space = false
			l.x = svgLength(x, l.viewport.Width, s.size, l.x)
			l.y = svgLength(y, l.viewport.Height, s.size, l.y)
			origin, anchor = l.x, s.anchor
		}
		l.x += svgLength(dx, l.viewport.Width, s.size, 0)
		l.y += svgLength(dy, l.viewport.Height, s.size, 0)
		t.Name = group
		tokens = append(tokens, t)
		styles = append(styles, s)
	}
	begin(start, style)
	for len(styles) > 0 {
		token, err := d.Token()
		if err != nil {
			return appError("workspace.svgInvalid")
		}
		s := styles[len(styles)-1]
		switch t := token.(type) {
		case xml.StartElement:
			if t.Name.Local != "tspan" && t.Name.Local != "a" {
				if err := d.Skip(); err != nil {
					return appError("workspace.svgInvalid")
				}
				continue
			}
			if len(styles) > 64 {
				return appError("workspace.svgTooLarge")
			}
			if err := l.sheet.apply(&t); err != nil {
				return err
			}
			begin(t, s.derive(t))
		case xml.EndElement:
			tokens = append(tokens, xml.EndElement{Name: group})
			styles = styles[:len(styles)-1]
		case xml.CharData:
			raw := string(t)
			text := strings.Join(strings.Fields(raw), " ")
			if text == "" {
				space = true
				continue
			}
			if len(paths) > 0 && (space || strings.TrimLeft(raw, " \t\r\n") != raw) {
				text = " " + text
			}
			space = strings.TrimRight(raw, " \t\r\n") != raw
			data, err := l.glyphs(text, s)
			if err != nil {
				return err
			}
			path := xml.StartElement{Name: xml.Name{Local: "path"}, Attr: []xml.Attr{
				{Name: xml.Name{Local: "d"}, Value: data},
				{Name: xml.Name{Local: "transform"}},
			}}
			paths = append(paths, path)
			tokens = append(tokens, path, path.End())
		}
	}
	align()
	for _, t := range tokens {
		if err := e.EncodeToken(t); err != nil {
			return appError("workspace.svgInvalid")
		}
	}
	return nil
}

func (l *svgRenderer) glyphs(text string, s svgTextStyle) (string, error) {
	face, err := svgFont()
	if err != nil {
		return "", err
	}
	if s.size <= 0 {
		return "", nil
	}
	if s.size > 8192 || math.Abs(l.x) > 1e6 || math.Abs(l.y) > 1e6 || math.Abs(s.spacing) > 1e5 {
		return "", appError("workspace.svgTooLarge")
	}
	size := fixed.Int26_6(math.Round(s.size * 64))
	y := l.y
	switch s.baseline {
	case "middle", "central":
		y += s.size * .35
	case "hanging", "text-before-edge":
		y += s.size * .85
	case "text-after-edge":
		y -= s.size * .15
	}
	var data []byte
	for _, r := range text {
		index, err := face.GlyphIndex(&l.buf, r)
		if err != nil {
			return "", err
		}
		advance, err := face.GlyphAdvance(&l.buf, index, size, font.HintingNone)
		if err != nil {
			return "", err
		}
		segments, err := face.LoadGlyph(&l.buf, index, size, nil)
		if err != nil {
			return "", err
		}
		l.segments += len(segments)
		if l.segments > 200_000 {
			return "", appError("workspace.svgTooLarge")
		}
		for _, seg := range segments {
			data = append(data, "MLQC"[seg.Op])
			count := [...]int{1, 1, 2, 3}[seg.Op]
			for _, p := range seg.Args[:count] {
				data = strconv.AppendFloat(data, l.x+float64(p.X)/64, 'f', 2, 64)
				data = append(data, ',')
				data = strconv.AppendFloat(data, y+float64(p.Y)/64, 'f', 2, 64)
				data = append(data, ' ')
			}
		}
		l.x += float64(advance)/64 + s.spacing
	}
	return string(data), nil
}
