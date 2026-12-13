package chat

import (
	_ "embed"
	"io"
	"strconv"
	"strings"

	uinode "github.com/onix-engine/onix/scene/node"
	"github.com/signintech/gopdf"
)

// Noto Sans SC Regular, SIL Open Font License 1.1 (LICENSE.NotoSansSC).
// The PDF contains only the glyphs used in this document.
//
//go:embed NotoSansSC-Regular.ttf
var workspaceFont []byte

// Use the same sanitized GFM tree as the on-screen preview. Keep the text
// selectable, with no dependency on a browser, system fonts or network access.
func markdownPDF(w io.Writer, source string) error {
	body, err := markdownTree(source)
	if err != nil {
		return err
	}
	var doc pdfDocument
	doc.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	if err := doc.AddTTFFontData("Noto", workspaceFont); err != nil {
		return err
	}
	doc.AddPage()
	doc.y = pdfMargin
	if err := doc.blocks(body, 0); err != nil {
		return err
	}
	return doc.Write(w)
}

type pdfDocument struct {
	gopdf.GoPdf
	y float64
}

const pdfMargin = 46

func (doc *pdfDocument) blocks(parent *uinode.Node, indent float64) error {
	ordinal, _ := strconv.Atoi(parent.AttrValue("start"))
	ordinal = max(1, ordinal)
	for _, n := range parent.Children {
		if n.Type != uinode.ElementNode {
			continue
		}
		size, prefix := 11.5, ""
		switch n.Data {
		case "table", "thead", "tbody", "ul", "ol", "blockquote":
			offset := 0.0
			if n.Data == "blockquote" {
				offset = 16
			}
			if err := doc.blocks(n, min(120, indent+offset)); err != nil {
				return err
			}
			continue
		case "h1", "h2", "h3", "h4", "h5", "h6":
			size = []float64{22, 18, 16, 14, 13, 12}[n.Data[1]-'1']
			doc.y += 6
		case "pre", "tr":
			size = 10
		case "li":
			prefix = "•  "
			if parent.Data == "ol" {
				prefix = strconv.Itoa(ordinal) + ".  "
				ordinal++
			}
		case "hr":
			doc.space(14)
			doc.SetStrokeColor(174, 186, 203)
			doc.Line(pdfMargin, doc.y+5, gopdf.PageSizeA4.W-pdfMargin, doc.y+5)
			doc.y += 14
			continue
		}
		var text strings.Builder
		text.WriteString(prefix)
		pdfInline(&text, n)
		line := strings.TrimRight(text.String(), "\n\r")
		if n.Data != "pre" {
			line = strings.TrimSpace(line)
		}
		if line != "" {
			if err := doc.paragraph(line, size, indent, n.Data); err != nil {
				return err
			}
		}
		if n.Data == "li" {
			for _, sub := range n.Children {
				if sub.Type == uinode.ElementNode && (sub.Data == "ul" || sub.Data == "ol") {
					if err := doc.blocks(sub, min(120, indent+16)); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func pdfInline(out *strings.Builder, node *uinode.Node) {
	first := true
	for _, n := range node.Children {
		if n.Type == uinode.TextNode {
			if node.Data != "code" && strings.TrimSpace(n.Data) == "" && strings.Contains(n.Data, "\n") {
				continue
			}
			out.WriteString(n.Data)
			continue
		}
		if n.Type != uinode.ElementNode {
			continue
		}
		switch n.Data {
		case "ul", "ol":
			continue
		case "br":
			out.WriteByte('\n')
		case "td", "th":
			if !first {
				out.WriteString("   |   ")
			}
			first = false
		case "img":
			out.WriteString(n.AttrValue("alt"))
		case "input":
			if _, checked := n.Attr("checked"); checked {
				out.WriteString("[x] ")
			} else {
				out.WriteString("[ ] ")
			}
		}
		pdfInline(out, n)
		if n.Data == "p" {
			out.WriteByte('\n')
		}
	}
}

func (doc *pdfDocument) space(height float64) {
	if doc.y+height > gopdf.PageSizeA4.H-pdfMargin {
		doc.AddPage()
		doc.y = pdfMargin
	}
}

func (doc *pdfDocument) paragraph(text string, size, indent float64, tag string) error {
	if err := doc.SetFont("Noto", "", size); err != nil {
		return err
	}
	width := gopdf.PageSizeA4.W - 2*pdfMargin - indent
	padding := 0.0
	if tag == "pre" {
		padding = 8
	}
	text = strings.NewReplacer("\t", "    ", "\r", "").Replace(text)
	lines, err := doc.SplitTextWithWordWrap(text, width-2*padding)
	if err != nil {
		return err
	}
	height := size * 1.55
	for _, line := range lines {
		doc.space(height)
		doc.SetTextColor(33, 44, 62)
		if size > 12 {
			doc.SetTextColor(23, 63, 132)
		}
		if tag == "pre" {
			doc.SetFillColor(241, 245, 250)
			doc.RectFromUpperLeftWithStyle(pdfMargin+indent, doc.y, width, height, "F")
		}
		doc.SetXY(pdfMargin+indent+padding, doc.y+size*1.15)
		if line != "" {
			if err := doc.Text(line); err != nil {
				return err
			}
		}
		doc.y += height
	}
	doc.y += 5
	return nil
}
