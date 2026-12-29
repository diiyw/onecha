package main

import (
	"fmt"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
	"github.com/onix-engine/onix/ui/html"
)

// Main relays input to the chat module. Without a scene behavior the engine
// delivers HTML and keyboard input to the scene root, which has no OnMessage,
// so clicks and keys are silently dropped.
type Main struct{}

func applyPageInsets(world *ecs.World, viewportHeight int, top, overlap float32) error {
	// Both insets are fractions of the full surface, even with the keyboard open.
	topInset := float32(viewportHeight) * top
	// A zero height makes the HTML surface follow the window again.
	var height float32
	if overlap > 0 {
		height = max(1, float32(viewportHeight)*(1-overlap))
	}
	for page, surface := range world.Query[html.Surface]().All {
		// Keep backgrounds and scrims edge-to-edge, moving only their content.
		for _, id := range []string{"toolbar", "history-head", "ws-safe-area"} {
			node, _ := html.NodeByID(world, page, id)
			node.SetAttribute("style", fmt.Sprintf("margin-top:%.2fpx", topInset))
			if id == "history-head" {
				if overlap > 0 || viewportHeight < 640 {
					node.SetAttribute("data-compact", "true")
				} else {
					node.RemoveAttribute("data-compact")
				}
			}
		}
		for _, id := range []string{"model-picker", "update-prompt"} {
			dialog, _ := html.NodeByID(world, page, id)
			dialog.SetAttribute("style", fmt.Sprintf("padding-top:%.2fpx", topInset+16))
		}
		if surface.Ref().Height != height {
			surface.Mut().Height = height
		}
	}
	focus, _ := world.GetResource[*scene.InputFocus]()
	if overlap == 0 || focus == nil || focus.Keyboard == 0 {
		return nil
	}
	// Measure the focused field in the resized scroller before moving it into view.
	if err := html.Sync(world); err != nil {
		return err
	}
	content, ok := world.Get[html.ScrollContent](focus.Keyboard)
	if !ok {
		return nil
	}
	scroll := world.GetMut[scene.UIScroll](content.Area)
	size, ok := world.Get[scene.Size2D](focus.Keyboard)
	if !ok || scroll == nil || !scroll.Vertical {
		return nil
	}
	visible := scroll.ViewportSize.Y()
	offset := max(scroll.Position.Y(), -content.Y)
	offset = min(offset, visible-content.Y-min(size.Height, visible))
	scroll.Position[1] = min(0, max(visible-scroll.ContentSize.Y(), offset))
	return nil
}

func (*Main) OnMessage(c *module.Context, message module.Message) error {
	if message.Topic == module.InputTopic {
		return c.Forward("chat", message)
	}
	return nil
}

// Onix draws the HTML caret with the native text field skin.
func syncTextFieldCaretStyle(context *ecs.SystemContext) error {
	world := context.World
	for page := range world.Query[html.Surface]().All {
		app, ok := html.NodeByID(world, page, "app")
		if !ok {
			continue
		}
		theme, _ := app.Attribute("data-theme")
		for field, row := range world.Query2[html.Control, ui.TextField]().All {
			if row.A.Ref().Owner != page {
				continue
			}
			hasOverride := world.Has[ui.StyleOverride[ui.TextFieldStyle]](field)
			if theme == "light" && !hasOverride {
				style := ui.DefaultSkin(ui.DefaultTheme()).TextField
				style.Caret = ui.ColorSurface(graphics.ColorFromRGB(0x18, 0x22, 0x34))
				context.Commands.Insert(field, ui.StyleOverride[ui.TextFieldStyle]{Value: style})
			} else if theme != "light" && hasOverride {
				context.Commands.Remove[ui.StyleOverride[ui.TextFieldStyle]](field)
			}
		}
	}
	return nil
}

// Onix binds retained transcript visuals only while the vertical axis is
// active. Keep it active and use the measured scroll range to show its bar.
func syncTranscriptScrollbarVisibility(context *ecs.SystemContext) error {
	world := context.World
	for page := range world.Query[html.Surface]().All {
		messages, ok := html.NodeByID(world, page, "messages")
		if !ok {
			continue
		}
		area, ok := messages.ScrollContainer()
		if !ok {
			continue
		}
		scroll := world.GetRef[scene.UIScroll](area)
		visible := !scroll.DisableInput && scroll.ContentSize.Y() > scroll.ViewportSize.Y()
		for _, bar := range world.Query2[html.ScrollbarPart, scene.Visibility]().All {
			if bar.A.Ref().Area == area && bar.A.Ref().Axis == html.ScrollbarVertical && bar.B.Ref().Visible != visible {
				bar.B.Mut().Visible = visible
			}
		}
	}
	return nil
}
