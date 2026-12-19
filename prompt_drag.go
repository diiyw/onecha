package main

import (
	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
	"github.com/onix-engine/onix/ui/html"
)

type promptDrag struct {
	field     ecs.Entity
	lastY     float32
	scrolling bool
}

func promptDragSystem() ecs.SystemConfig {
	return ecs.SystemConfig{
		Name:   "scroll_prompt_on_drag",
		After:  []string{"update_ui"},
		System: scrollPromptOnDrag,
	}
}

// Onix has already placed the caret. It only starts selection for presses on
// the text, leaving scrollbar grabs to the native textarea.
func beginPromptDrag(world *ecs.World, state *input.State) ecs.Entity {
	focus, _ := world.GetResource[*scene.InputFocus]()
	if focus == nil || focus.Keyboard == 0 {
		return 0
	}
	id := focus.Keyboard
	control := world.GetRef[html.Control](id)
	field := world.GetRef[ui.TextField](id)
	if control == nil || control.ID != "prompt" || field == nil || !field.Selecting {
		return 0
	}
	// The track has zero height while the whole draft fits.
	track, _ := ui.FindPart[ui.ScrollTrackVerticalPart, ui.SurfaceStyle](world, id)
	if size := world.GetRef[scene.Size2D](track); size == nil || size.Height <= 0 {
		return 0
	}
	field = world.GetMut[ui.TextField](id)
	field.Selecting = false
	if field.Caret != field.Anchor {
		// Undo a selection extended by a move in the same frame as the press.
		field.Caret = field.Anchor
		state.SetTextInputSelection(field.Caret, field.Caret)
	}
	return id
}

func scrollPromptOnDrag(context *ecs.SystemContext) error {
	world := context.World
	state, _ := world.GetResource[*input.State]()
	pointer := state.Pointer()
	drag := context.Local[promptDrag, promptDrag]()
	if pointer.Pressed {
		*drag = promptDrag{field: beginPromptDrag(world, state), lastY: pointer.PressY}
	}
	if drag.field == 0 {
		return nil
	}
	const slop = 8
	dy := drag.lastY - pointer.Y
	if dy != 0 && (drag.scrolling || dy >= slop || dy <= -slop) {
		if area := world.GetMut[ui.Textarea](drag.field); area != nil {
			// Layout clamps the offset and keeps the caret from pulling it back.
			area.RestoreScroll(area.ScrollX, area.ScrollY+dy)
		}
		drag.lastY = pointer.Y
		drag.scrolling = true
	}
	if !pointer.Down {
		*drag = promptDrag{}
	}
	return nil
}
