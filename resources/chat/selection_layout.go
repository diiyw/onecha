package chat

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-icons/twemoji"
	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/mgl32"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type selectionCell struct {
	htmlui.Rect
	value            string
	line, start, end int
}

// HTML places text and emoji relative to their nearest overflow container.
// Walk back through code blocks, tables and tool output to the transcript.
func (s *messageSelection) fragment(c *module.Content, entity ecs.Entity, w, h float32) (htmlui.Rect, bool) {
	r := htmlui.Rect{Width: w, Height: h}
	for entity != s.area {
		transform := c.Ref[scene.UITransform](entity)
		parent, ok := c.Get[scene.Parent](entity)
		if !ok || transform == nil || entity == c.Root() {
			return r, false
		}
		// Scroll input can arrive before Onix updates the visual transforms.
		if content := c.Ref[htmlui.ScrollContent](entity); content != nil && content.Area == s.area {
			r.X += content.X + s.offset.X()
			r.Y += content.Y + s.offset.Y()
		} else {
			r.X += transform.Translation.X.Value
			r.Y += transform.Translation.Y.Value
		}
		entity = parent.Entity
		if sc := c.Ref[scene.UIScroll](entity); sc != nil {
			if r.X+w <= 0 || r.Y+h <= 0 || r.X >= sc.ViewportSize.X() || r.Y >= sc.ViewportSize.Y() {
				return r, false
			}
		}
	}
	r.X += s.viewport.X
	r.Y += s.viewport.Y
	center := mgl32.Vec2{r.X + w/2, r.Y + h/2}
	return r, inside(s.box, center.Sub(s.offset))
}

func (m *Mod) selectionCells(s *messageSelection) []selectionCell {
	c := m.context.Content()
	var cells []selectionCell
	for entity, access := range c.Query[scene.Text2D]() {
		text := access.Ref()
		layout := text.Prelayout
		if len(layout.Glyphs) == 0 || strings.TrimSpace(text.Value.String()) == "" {
			continue
		}
		r, ok := s.fragment(c, entity, layout.Width, layout.Height)
		if !ok {
			continue
		}
		for _, glyph := range layout.Glyphs {
			if unicode.IsSpace(glyph.Rune) {
				continue
			}
			box := r
			box.X += glyph.PenX - float32(layout.OriginX)
			box.Width = float32(glyph.Advance)
			cells = append(cells, selectionCell{Rect: box, value: string(glyph.Rune)})
		}
	}
	// A Twemoji sprite can represent several Unicode scalars.
	emoji := make(map[*graphics.Texture]string)
	for start, end := twemoji.Find(s.text, 0); start >= 0; start, end = twemoji.Find(s.text, end) {
		value := s.text[start:end]
		if texture := m.images.emoji[twemoji.Lookup(value)]; texture != nil {
			emoji[texture] = value
		}
	}
	if len(emoji) != 0 {
		for entity, access := range c.Query[scene.Sprite2D]() {
			sprite := access.Ref()
			if value, ok := emoji[sprite.Texture]; ok {
				if r, ok := s.fragment(c, entity, sprite.Width, sprite.Height); ok {
					cells = append(cells, selectionCell{Rect: r, value: value})
				}
			}
		}
	}
	// A line can mix fonts, inline code, and vertically centered images.
	slices.SortFunc(cells, func(a, b selectionCell) int {
		return cmp.Compare(a.Y+a.Height/2, b.Y+b.Height/2)
	})
	for i := 0; i < len(cells); {
		j := i + 1
		for j < len(cells) && cells[j].Y+cells[j].Height/2 < cells[i].Y+cells[i].Height {
			j++
		}
		slices.SortFunc(cells[i:j], func(a, b selectionCell) int { return cmp.Compare(a.X, b.X) })
		for k := i; k < j; k++ {
			cells[k].line = i
		}
		i = j
	}
	return mapSelectionText(cells, s.text)
}

// Only the visible portion of a long message may be painted. Match that
// whole span before recovering the original byte offsets and whitespace.
func mapSelectionText(cells []selectionCell, text string) []selectionCell {
	var visible strings.Builder
	for _, cell := range cells {
		visible.WriteString(cell.value)
	}
	source := strings.Join(strings.Fields(text), "")
	// Match individual rows in order when nested scrollers clip some lines.
	searchFrom := max(0, strings.Index(source, visible.String()))
	mapped := cells[:0]
	offset, compactOffset, consumed := 0, 0, 0
	for i := 0; i < len(cells); {
		first := i
		rowStart := consumed
		for i < len(cells) && cells[i].line == cells[first].line {
			consumed += len(cells[i].value)
			i++
		}
		row := visible.String()[rowStart:consumed]
		at := strings.Index(source[searchFrom:], row)
		if at < 0 {
			continue
		}
		searchFrom += at
		for compactOffset < searchFrom {
			r, size := utf8.DecodeRuneInString(text[offset:])
			if !unicode.IsSpace(r) {
				compactOffset += size
			}
			offset += size
		}
		for _, cell := range cells[first:i] {
			offset = len(text) - len(strings.TrimLeftFunc(text[offset:], unicode.IsSpace))
			cell.start = offset
			offset += len(cell.value)
			cell.end = offset
			mapped = append(mapped, cell)
		}
		compactOffset += len(row)
		searchFrom = compactOffset
	}
	return mapped
}

func (cell selectionCell) distance(p mgl32.Vec2) float32 {
	dx := max(cell.X-p[0], p[0]-cell.X-cell.Width, 0)
	dy := max(cell.Y-p[1], p[1]-cell.Y-cell.Height, 0)
	return float32(math.Hypot(float64(dx), float64(dy)))
}

func (s *messageSelection) nearest(p mgl32.Vec2) int {
	best, distance := -1, float32(math.MaxFloat32)
	for i, cell := range s.cells {
		if d := cell.distance(p); d < distance {
			best, distance = i, d
		}
	}
	return best
}

func (s *messageSelection) wordAt(index int) (int, int) {
	word := func(i int) bool {
		r, _ := utf8.DecodeRuneInString(s.cells[i].value)
		return !unicode.Is(unicode.Han, r) && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_')
	}
	first, last := index, index
	if word(index) {
		for first > 0 && s.cells[first-1].end == s.cells[first].start && word(first-1) {
			first--
		}
		for last+1 < len(s.cells) && s.cells[last].end == s.cells[last+1].start && word(last+1) {
			last++
		}
	}
	return first, last
}
