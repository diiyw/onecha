package main

import (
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

func (*Main) OnMessage(c *module.Context, message module.Message) error {
	if message.Topic == module.InputTopic {
		return c.Forward("chat", message)
	}
	return nil
}

// Onix draws the HTML caret with the native text field skin.
func syncPromptCaretStyle(context *ecs.SystemContext) error {
	world := context.World
	for page := range world.Query[html.Surface]().All {
		prompt, ok := html.ControlByID(world, page, "prompt")
		if !ok {
			continue
		}
		app, _ := html.NodeByID(world, page, "app")
		theme, _ := app.Attribute("data-theme")
		hasOverride := world.Has[ui.StyleOverride[ui.TextFieldStyle]](prompt)
		if theme == "light" && !hasOverride {
			style := ui.DefaultSkin(ui.DefaultTheme()).TextField
			style.Caret = ui.ColorSurface(graphics.ColorFromRGB(0x18, 0x22, 0x34))
			context.Commands.Insert(prompt, ui.StyleOverride[ui.TextFieldStyle]{Value: style})
		} else if theme != "light" && hasOverride {
			context.Commands.Remove[ui.StyleOverride[ui.TextFieldStyle]](prompt)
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
