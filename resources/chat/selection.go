package chat

import (
	"fmt"
	"strings"
	"time"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/mgl32"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

const selectionDelay = 450 * time.Millisecond

type selectionPress struct {
	area          ecs.Entity
	viewport      htmlui.Rect
	offset, point mgl32.Vec2
	deadline      time.Time
	timer         *time.Timer
}

type messageSelection struct {
	node                module.HTMLNode
	area                ecs.Entity
	box, viewport       htmlui.Rect
	offset, press       mgl32.Vec2
	text                string
	cells               []selectionCell
	start, end          int // Byte range in text, independent of the visible cells.
	dragging, fromStart bool
	refreshAfterLayout  bool
	pausedScroll        []ecs.Entity
}

func inside(r htmlui.Rect, p mgl32.Vec2) bool {
	return p[0] >= r.X && p[0] < r.X+r.Width && p[1] >= r.Y && p[1] < r.Y+r.Height
}

func (m *Mod) beginSelection(p mgl32.Vec2) {
	m.cancelSelectionPress()
	c := m.context.Content()
	messages, _ := c.HTMLNode(c.Root(), "messages")
	viewport, ok := messages.Bounds()
	if !ok || !inside(viewport, p) {
		m.clearSelection()
		return
	}
	area, _ := messages.ScrollContainer()
	scroll := c.Ref[scene.UIScroll](area)
	if scroll == nil {
		return
	}
	m.selectionPress = &selectionPress{
		area: area, viewport: viewport, offset: scroll.Position, point: p,
		deadline: time.Now().Add(selectionDelay),
	}
	// Idle windows need a frame even if the pointer hasn't moved.
	if m.wake != nil {
		m.selectionPress.timer = time.AfterFunc(selectionDelay, m.wake)
	}
}

func (m *Mod) cancelSelectionPress() {
	if press := m.selectionPress; press != nil && press.timer != nil {
		press.timer.Stop()
	}
	m.selectionPress = nil
}

func (m *Mod) updateSelection() {
	c := m.context.Content()
	if s := m.selection; s != nil {
		scroll := c.Ref[scene.UIScroll](s.area)
		box, ok := s.node.Bounds()
		if !ok || scroll == nil || box.X != s.box.X || box.Y != s.box.Y || box.Width != s.box.Width ||
			!strings.HasPrefix(m.messageText[s.node], s.text) {
			m.clearSelection()
			return
		}
		if scroll.Position != s.offset || s.refreshAfterLayout {
			// A jump can cross the entire set of painted rows. Onix mounts
			// the destination text during the following UI synchronization.
			s.refreshAfterLayout = scroll.Position.Sub(s.offset).Len() >= s.viewport.Height
			s.offset = scroll.Position
			s.cells = m.selectionCells(s)
			m.drawSelection()
			if s.refreshAfterLayout && m.wake != nil {
				m.wake()
			}
		}
	}
	press := m.selectionPress
	if press == nil {
		return
	}
	scroll := c.Ref[scene.UIScroll](press.area)
	if scroll == nil || scroll.Position.Sub(press.offset).Len() > swipeSlop {
		m.cancelSelectionPress()
		return
	}
	if time.Now().Before(press.deadline) {
		return
	}
	m.clearSelection()
	for node, text := range m.messageText {
		box, ok := node.Bounds()
		if !ok || text == "" || !inside(box, press.point.Sub(scroll.Position)) {
			continue
		}
		s := &messageSelection{
			node: node, text: text, area: press.area, viewport: press.viewport,
			box: box, offset: scroll.Position,
		}
		s.cells = m.selectionCells(s)
		index := s.nearest(press.point)
		if index < 0 || s.cells[index].distance(press.point) > swipeSlop {
			return
		}
		first, last := s.wordAt(index)
		s.start, s.end = s.cells[first].start, s.cells[last].end
		m.selection = s
		m.dragSelection(press.point, false)
		m.drawSelection()
		return
	}
}

func (m *Mod) handleSelection(event module.Input) bool {
	e := event.Event
	p := mgl32.Vec2{e.X, e.Y}
	s := m.selection
	if e.Kind == scene.InputEventPress {
		if s != nil {
			if menu, ok := m.node("selection-menu").Bounds(); ok && inside(menu, p) {
				return true
			}
			distance := func(id string) float32 {
				r, ok := m.node(id).Bounds()
				if !ok {
					return 21
				}
				return p.Sub(mgl32.Vec2{r.X + r.Width/2, r.Y + r.Height/2}).Len()
			}
			left, right := distance("selection-start"), distance("selection-end")
			if min(left, right) <= 20 {
				m.dragSelection(p, left < right)
				return true
			}
		}
		if m.drawerPage == drawerClosed && m.picker == pickerClosed && event.HTMLID == "" {
			m.beginSelection(p)
		} else {
			m.clearSelection()
		}
		return false
	}
	if press := m.selectionPress; press != nil {
		switch e.Kind {
		case scene.InputEventMove, scene.InputEventRelease:
			if p.Sub(press.point).Len() > swipeSlop {
				m.cancelSelectionPress()
			} else if e.Kind == scene.InputEventRelease {
				m.updateSelection()
				if m.selectionPress != nil {
					// A tap dismisses the old range; a swipe keeps it.
					m.clearSelection()
				}
				s = m.selection
			}
		case scene.InputEventCancel, scene.InputEventWheel, scene.InputEventKeyDown:
			m.cancelSelectionPress()
		}
	}
	if s == nil {
		return false
	}
	switch e.Kind {
	case scene.InputEventCancel:
		m.stopSelectionDrag()
	case scene.InputEventKeyDown:
		if e.Key == input.KeyEscape {
			m.clearSelection()
			return true
		}
		state, ok := m.context.Content().Resource[*input.State]()
		if ok && state.KeyModifiers(e.Key)&(input.ModifierControl|input.ModifierSuper) != 0 {
			switch e.Key {
			case input.KeyA:
				m.selectAll()
				return true
			case input.KeyC:
				m.copySelection()
				return true
			}
		}
	case scene.InputEventMove, scene.InputEventRelease:
		if !s.dragging {
			return false
		}
		if e.Kind == scene.InputEventRelease {
			m.stopSelectionDrag()
		} else if len(s.cells) != 0 && p.Sub(s.press).Len() > swipeSlop {
			cell := s.cells[s.nearest(p)]
			start, end := s.start, s.end
			if s.fromStart || cell.start < s.start {
				if cell.start < s.end {
					s.start = cell.start
				}
				s.fromStart = true
			} else {
				s.end = cell.end
			}
			if start != s.start || end != s.end {
				m.drawSelection()
			}
		}
		return true
	}
	return false
}

func (m *Mod) dragSelection(p mgl32.Vec2, start bool) {
	s := m.selection
	s.press = p
	s.dragging, s.fromStart = true, start
	c := m.context.Content()
	// Nested code blocks and tool outputs also listen to the same pointer.
	for entity, access := range c.Query[scene.UIScroll]() {
		if access.Ref().DisableDrag {
			continue
		}
		for parent := entity; parent != 0; {
			if parent == s.area {
				access.Mut().DisableDrag = true
				s.pausedScroll = append(s.pausedScroll, entity)
				break
			}
			link, _ := c.Get[scene.Parent](parent)
			parent = link.Entity
		}
	}
}

func (m *Mod) stopSelectionDrag() {
	s := m.selection
	s.dragging = false
	for _, entity := range s.pausedScroll {
		if scroll := m.context.Content().Mut[scene.UIScroll](entity); scroll != nil {
			scroll.DisableDrag = false
		}
	}
	s.pausedScroll = nil
}

func (m *Mod) clearSelection() {
	m.cancelSelectionPress()
	s := m.selection
	if s == nil {
		return
	}
	if s.dragging {
		m.stopSelectionDrag()
	}
	m.hideSelection()
	m.selection = nil
}

func (m *Mod) hideSelection() {
	m.node("selection-highlights").Clear()
	m.node("selection-highlights").SetHidden(true)
	m.node("selection-start").SetHidden(true)
	m.node("selection-end").SetHidden(true)
	m.node("selection-menu").SetHidden(true)
}

func (m *Mod) selectAll() {
	s := m.selection
	s.start, s.end = 0, len(s.text)
	m.drawSelection()
}

func (m *Mod) copySelection() {
	s := m.selection
	m.copyText(s.text[s.start:s.end], func(ok bool) {
		if m.selection == s {
			if ok {
				m.clearSelection()
			} else {
				m.node("selection-copy").SetText(m.tr("message.copyFailed"))
			}
		}
	})
}

func (m *Mod) drawSelection() {
	s := m.selection
	cells := s.cells
	for len(cells) > 0 && cells[0].end <= s.start {
		cells = cells[1:]
	}
	for len(cells) > 0 && cells[len(cells)-1].start >= s.end {
		cells = cells[:len(cells)-1]
	}
	if len(cells) == 0 {
		m.hideSelection()
		return
	}
	highlights := m.node("selection-highlights")
	highlights.Clear()
	highlights.SetHidden(false)
	position := func(node module.HTMLNode, x, y float32) {
		node.SetAttribute("style", fmt.Sprintf("left:%.2fpx;top:%.2fpx", x, y))
		node.SetHidden(false)
	}
	first, last := cells[0], cells[len(cells)-1]
	top, bottom := s.viewport.Y, s.viewport.Y+s.viewport.Height
	for i := 0; i < len(cells); {
		left, right := cells[i], cells[i]
		i++
		for i < len(cells) && cells[i].line == left.line {
			right = cells[i]
			i++
		}
		// Partially visible lines must stop at the transcript edges.
		x, y := max(left.X, s.viewport.X), max(left.Y, top)
		width := min(right.X+right.Width, s.viewport.X+s.viewport.Width) - x
		height := min(left.Y+left.Height, bottom) - y
		if width <= 0 || height <= 0 {
			continue
		}
		rect := m.template("tpl-selection-highlight").Clone()
		rect.RemoveAttribute("id")
		rect.SetAttribute("style", fmt.Sprintf("left:%.2fpx;top:%.2fpx;width:%.2fpx;height:%.2fpx", x, y, width, height))
		highlights.Append(rect)
		rect.SetHidden(false)
	}
	endY := min(bottom-7, last.Y+last.Height+6)
	if first.start == s.start {
		position(m.node("selection-start"), first.X-7, max(top, first.Y-13))
	} else {
		m.node("selection-start").SetHidden(true)
	}
	if last.end == s.end {
		position(m.node("selection-end"), last.X+last.Width-7, endY-7)
	} else {
		m.node("selection-end").SetHidden(true)
	}
	x := min(max(first.X-78, 6), s.viewport.Width-162)
	y := first.Y - 64
	if y < top {
		y = min(last.Y+last.Height+20, bottom-44)
		if y < endY+14 {
			y = top + 24
		}
	}
	m.node("selection-copy").SetText(m.tr("selection.copy"))
	position(m.node("selection-menu"), x, y)
}
