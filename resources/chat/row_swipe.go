package chat

import (
	"math"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
)

const (
	swipeActionWidth = 76
	swipeSlop        = 8
	swipeSnap        = swipeActionWidth / 2
)

type swipePress struct {
	id, controlID string
	x, y          float32
	horizontal    bool
}

// rowSwipe tracks one revealed action and suppresses the click after a drag.
type rowSwipe struct {
	press    swipePress
	openID   string
	ignoreID string
}

func (s *rowSwipe) handle(event module.Input, id string, setOffset func(string, float32)) {
	swipe := &s.press
	switch event.Event.Kind {
	case scene.InputEventPress:
		s.ignoreID = ""
		if id != s.openID {
			s.close(setOffset)
		}
		*swipe = swipePress{id: id, controlID: event.HTMLID, x: event.Event.X, y: event.Event.Y}
	case scene.InputEventMove, scene.InputEventRelease:
		if swipe.id == "" {
			return
		}
		dx := swipe.x - event.Event.X
		dy := swipe.y - event.Event.Y
		if !swipe.horizontal {
			horizontal, vertical := math.Abs(float64(dx)), math.Abs(float64(dy))
			if horizontal < swipeSlop && vertical < swipeSlop {
				if event.Event.Kind == scene.InputEventRelease {
					*swipe = swipePress{}
				}
				return
			}
			// The engine can emit a click when a drag ends over the pressed button.
			s.ignoreID = swipe.controlID
			if vertical >= horizontal {
				s.close(setOffset)
				*swipe = swipePress{}
				return
			}
			swipe.horizontal = true
		}
		offset := dx
		if s.openID == swipe.id {
			offset += swipeActionWidth
		}
		if event.Event.Kind == scene.InputEventRelease {
			s.openID = ""
			if offset >= swipeSnap {
				s.openID = swipe.id
				offset = swipeActionWidth
			} else {
				offset = 0
			}
			setOffset(swipe.id, offset)
			*swipe = swipePress{}
			return
		}
		setOffset(swipe.id, min(max(offset, 0), swipeActionWidth))
	case scene.InputEventCancel:
		s.reset(setOffset)
	case scene.InputEventKeyDown:
		s.ignoreID = ""
	}
}

func (s *rowSwipe) suppressClick(id string) bool {
	if id == "" || s.ignoreID != id {
		return false
	}
	s.ignoreID = ""
	return true
}

func (s *rowSwipe) close(setOffset func(string, float32)) {
	if s.openID != "" {
		setOffset(s.openID, 0)
		s.openID = ""
	}
}

func (s *rowSwipe) reset(setOffset func(string, float32)) {
	if s.press.horizontal && s.press.id != s.openID {
		setOffset(s.press.id, 0)
	}
	s.close(setOffset)
	*s = rowSwipe{}
}

func (m *Mod) handleProviderSwipe(event module.Input) {
	control, provider := strings.CutPrefix(event.HTMLID, "provider-")
	action, id, _ := strings.Cut(control, "-")
	if !provider || (action != "edit" && action != "toggle" && action != "delete") {
		id = ""
	}
	m.providerSwipe.handle(event, id, m.setProviderSwipeOffset)
}

func (m *Mod) setProviderSwipeOffset(id string, offset float32) {
	row := m.node("provider-row-" + id)
	m.node("provider-delete-" + id).SetHidden(offset == 0)
	if offset == 0 {
		row.RemoveAttribute("style")
		row.SetAttribute("class", "provider-row")
		return
	}
	row.SetAttribute("class", "provider-row provider-row-open")
	row.SetAttribute("style", "left: "+strconv.FormatFloat(-float64(offset), 'f', -1, 32)+"px")
}

func (m *Mod) resetProviderSwipe() {
	m.providerSwipe.reset(m.setProviderSwipeOffset)
}
