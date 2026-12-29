package main

import (
	"github.com/onix-engine/onix"
	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/project"
	"github.com/onix-engine/onix/window/webview"
)

var hostApp *onix.App

func main() {
	plan, source, err := project.OpenModuleProject()
	if err != nil {
		panic(err)
	}
	webview.Register()
	app := onix.NewApp()
	hostApp = app
	registry, err := OnixRegistry()
	if err != nil {
		panic(err)
	}
	if err := OnixInstallSystems(app); err != nil {
		panic(err)
	}
	if err := app.AddSystem(onix.StageUpdate, promptDragSystem()); err != nil {
		panic(err)
	}
	if err := app.AddSystem(onix.StagePostUpdate, ecs.SystemConfig{
		Name:   "sync_text_field_caret_style",
		After:  []string{"sync_ui"},
		Before: []string{"sync_ui_after_layout"},
		System: syncTextFieldCaretStyle,
	}); err != nil {
		panic(err)
	}
	if err := app.AddSystem(onix.StagePostUpdate, ecs.SystemConfig{
		Name:   "sync_transcript_scrollbar_visibility",
		After:  []string{"sync_ui"},
		Before: []string{"sync_ui_global_transform"},
		System: syncTranscriptScrollbarVisibility,
	}); err != nil {
		panic(err)
	}
	if err := OnixOpenWindow(app, plan.Spec, source); err != nil {
		panic(err)
	}
	if _, err := app.LoadModules[OnixContentProfile](plan, registry, OnixModuleOptions(source)); err != nil {
		panic(err)
	}
	if err := app.Run(); err != nil {
		panic(err)
	}
}
