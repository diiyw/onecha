package chat

import (
	"bytes"
	"encoding/xml"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	onixsvg "github.com/onix-engine/onix/images/svg"
)

func workspaceSVGToJPG(w io.Writer, source string) error {
	pixels, err := renderWorkspaceSVG(source, false)
	if err != nil {
		return err
	}
	return jpeg.Encode(w, pixels, &jpeg.Options{Quality: 95})
}

func renderWorkspaceSVG(source string, preview bool) (*image.RGBA, error) {
	if preview {
		return rasterizeWorkspaceSVG(source, 768, 2048)
	}
	return rasterizeWorkspaceSVG(source, 0, 0)
}

func rasterizeWorkspaceSVG(source string, minSide, maxSide int) (*image.RGBA, error) {
	decoder := xml.NewDecoder(strings.NewReader(strings.TrimPrefix(source, "\ufeff")))
	var out bytes.Buffer
	encoder := xml.NewEncoder(&out)
	var layout svgRenderer
	if err := layout.sheet.parse(source); err != nil {
		return nil, err
	}
	var size image.Point
	styles := []svgTextStyle{{size: 16}}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, appError("workspace.svgInvalid")
		}
		switch t := token.(type) {
		case xml.StartElement:
			if len(styles) == 1 {
				if t.Name.Local != "svg" || size.X != 0 {
					return nil, appError("workspace.svgInvalid")
				}
				size, layout.viewport, err = workspaceSVGSize(t, minSide, maxSide)
				if err != nil {
					return nil, err
				}
			}
			if len(styles) > 128 || out.Len() > 8<<20 {
				return nil, appError("workspace.svgTooLarge")
			}
			if err := layout.sheet.apply(&t); err != nil {
				return nil, err
			}
			style := styles[len(styles)-1].derive(t)
			if t.Name.Local == "text" {
				if err := layout.outline(decoder, encoder, t, style); err != nil {
					return nil, err
				}
				continue
			}
			styles = append(styles, style)
			if err := layout.prepareShape(t); err != nil {
				return nil, err
			}
			token = t
		case xml.EndElement:
			styles = styles[:len(styles)-1]
		case xml.CharData:
			if len(styles) == 1 && len(bytes.TrimSpace(t)) > 0 {
				return nil, appError("workspace.svgInvalid")
			}
			continue
		default:
			continue
		}
		if err := encoder.EncodeToken(token); err != nil {
			return nil, appError("workspace.svgInvalid")
		}
	}
	if err := encoder.Close(); err != nil || size.X == 0 {
		return nil, appError("workspace.svgInvalid")
	}
	raster, err := onixsvg.Render(&out, onixsvg.Options{Width: size.X, Height: size.Y, Background: color.White})
	if err != nil {
		return nil, appError("workspace.svgInvalid")
	}
	// Compositing onto white makes the straight and premultiplied bytes identical.
	return &image.RGBA{Pix: raster.Pix, Stride: raster.Stride, Rect: raster.Rect}, nil
}

// Read just the viewport before expanding text or allocating a raster. Use the
// renderer's own unit conversions and defaults for documents with no viewBox.
func workspaceSVGSize(root xml.StartElement, minSide, maxSide int) (image.Point, onixsvg.Rect, error) {
	for i, attr := range root.Attr {
		if (attr.Name.Local == "width" || attr.Name.Local == "height") && strings.HasSuffix(attr.Value, "%") {
			root.Attr[i].Value = ""
		}
	}
	header, err := xml.Marshal(struct {
		XMLName xml.Name   `xml:"svg"`
		Attrs   []xml.Attr `xml:",any,attr"`
	}{Attrs: root.Attr})
	if err != nil {
		return image.Point{}, onixsvg.Rect{}, appError("workspace.svgInvalid")
	}
	doc, err := onixsvg.Decode(bytes.NewReader(header))
	if err != nil {
		return image.Point{}, onixsvg.Rect{}, appError("workspace.svgInvalid")
	}
	w, h := int(math.Round(doc.Width)), int(math.Round(doc.Height))
	if w <= 0 || h <= 0 || w > 24_000_000/h || max(w, h) >= 65536 {
		return image.Point{}, onixsvg.Rect{}, appError("workspace.svgTooLarge")
	}
	viewport := doc.ViewBox
	if !doc.HasViewBox {
		viewport = onixsvg.Rect{Width: doc.Width, Height: doc.Height}
	}
	if maxSide > 0 {
		side := max(w, h)
		target := min(maxSide, max(minSide, side))
		w, h = max(1, w*target/side), max(1, h*target/side)
	}
	return image.Pt(w, h), viewport, nil
}

// Onix subdivides curves in user units before scaling to the output size.
// Reject extreme coordinates even when the viewport itself is small.
var svgPathNumber = regexp.MustCompile(`(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?`)

func (l *svgRenderer) prepareShape(t xml.StartElement) error {
	switch strings.ToLower(t.Name.Local) {
	case "path":
		for _, a := range t.Attr {
			if !strings.EqualFold(a.Name.Local, "d") {
				continue
			}
			for data := a.Value; len(data) > 0; {
				loc := svgPathNumber.FindStringIndex(data)
				if loc == nil {
					break
				}
				n, err := strconv.ParseFloat(data[loc[0]:loc[1]], 64)
				if err != nil || n > 1e6 {
					return appError("workspace.svgTooLarge")
				}
				data = data[loc[1]:]
			}
		}
	case "rect", "circle", "ellipse", "line", "use":
		// Onix treats percentages as pixels on shapes.
		for i, attr := range t.Attr {
			if !strings.HasSuffix(attr.Value, "%") {
				continue
			}
			var base float64
			switch attr.Name.Local {
			case "x", "x1", "x2", "cx", "rx", "width":
				base = l.viewport.Width
			case "y", "y1", "y2", "cy", "ry", "height":
				base = l.viewport.Height
			case "r":
				base = math.Hypot(l.viewport.Width, l.viewport.Height) / math.Sqrt2
			default:
				continue
			}
			t.Attr[i].Value = svgNumber(svgLength(attr.Value, base, 0, 0))
		}
	}
	return nil
}

func svgNumber(n float64) string {
	return strconv.FormatFloat(n, 'f', -1, 64)
}

func svgLength(value string, percent, em, fallback float64) float64 {
	value = strings.TrimSpace(value)
	scale := 1.0
	switch {
	case strings.HasSuffix(value, "%"):
		value, scale = value[:len(value)-1], percent/100
	case strings.HasSuffix(value, "em"):
		value, scale = value[:len(value)-2], em
	case strings.HasSuffix(value, "pt"):
		value, scale = value[:len(value)-2], 96.0/72
	default:
		value = strings.TrimSuffix(value, "px")
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(n*scale) || math.IsInf(n*scale, 0) {
		return fallback
	}
	return n * scale
}
