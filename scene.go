package main

import (
	"github.com/onix-engine/onix/module"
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
