package chat

import (
	"time"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
)

// Match the [data-closing] transitions in chat.html.
const overlayExitDuration = 180 * time.Millisecond

type overlayExit struct {
	panel, scrim module.HTMLNode
	end          time.Duration
	finish       func()
}

func (m *Mod) exitOverlay(panel, scrim string, finish func()) {
	// Without a scene clock Onix cannot advance CSS transitions.
	if _, ok := m.context.Content().Resource[*scene.Time](); !ok {
		finish()
		return
	}
	exit := &overlayExit{panel: m.node(panel), finish: finish}
	exit.panel.SetAttribute("data-closing", "")
	if scrim != "" {
		exit.scrim = m.node(scrim)
		exit.scrim.SetAttribute("data-closing", "")
	}
	m.closing = exit
}

func (m *Mod) cancelOverlayExit() {
	if exit := m.closing; exit != nil {
		exit.panel.RemoveAttribute("data-closing")
		exit.scrim.RemoveAttribute("data-closing")
		m.closing = nil
	}
}

// CSS starts at UI sync after dispatch. Use the render clock, since multiple
// fixed updates can run before the first frame of the transition is drawn.
func (m *Mod) FrameUpdate(c *module.Context, _ module.Tick) error {
	exit := m.closing
	if m.background.Load() != nil || exit == nil {
		return nil
	}
	clock, _ := c.Content().Resource[*scene.Time]()
	if exit.end == 0 {
		exit.end = clock.Elapsed + overlayExitDuration
	}
	if clock.Elapsed >= exit.end {
		m.replyMu.Lock()
		defer m.replyMu.Unlock()
		m.flushReplies()
		m.cancelOverlayExit()
		exit.finish()
	} else if m.wake != nil {
		m.wake()
	}
	return nil
}
