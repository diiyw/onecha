package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/project"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
	htmlui "github.com/onix-engine/onix/ui/html"
)

// TestClickToggles drives the real project headlessly and checks that a click
// on the + button and on the settings button reaches the module and unhides
// the matching overlay.
func TestClickToggles(t *testing.T) {
	source := os.DirFS(".")
	plan, err := project.CompileProject(source, ".")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := OnixRegistry()
	if err != nil {
		t.Fatal(err)
	}
	world := ecs.NewWorld()
	runtime, err := module.New[OnixContentProfile](world, plan, registry, OnixModuleOptions(source))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := runtime.Manager().StartEntry(); err != nil {
		t.Fatal(err)
	}
	if err := htmlui.Sync(world); err != nil {
		t.Fatal(err)
	}

	var page ecs.Entity
	for entity := range world.Query[htmlui.Surface]().All {
		page = entity
	}
	if page == 0 {
		t.Fatal("project has no HTML surface")
	}

	hidden := func(id string) bool {
		t.Helper()
		node, ok := htmlui.NodeByID(world, page, id)
		if !ok {
			t.Fatal("missing node", id)
		}
		markup, err := node.Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return containsHidden(markup)
	}
	click := func(id string) {
		t.Helper()
		if err := runtime.HandleHTMLEvent(htmlui.Event{Entity: page, ID: id, Kind: htmlui.EventClick}); err != nil {
			t.Fatal(err)
		}
		if err := runtime.Dispatch(); err != nil {
			t.Fatal(err)
		}
		if err := htmlui.Sync(world); err != nil {
			t.Fatal(err)
		}
	}

	if !hidden("panel") || !hidden("attach-sheet") || !hidden("attach-scrim") {
		t.Fatal("overlays must start hidden",
			"panel", hidden("panel"),
			"attach-sheet", hidden("attach-sheet"),
			"attach-scrim", hidden("attach-scrim"))
	}

	click("open-history")
	if hidden("history-page") || !hidden("drawer-scroll") {
		t.Fatal("drawer must open to chat history")
	}
	click("open-settings")
	if !hidden("history-page") || hidden("drawer-scroll") {
		t.Fatal("settings button did not switch pages")
	}
	click("open-providers")
	if !hidden("drawer-scroll") || hidden("providers-page") {
		t.Fatal("providers button did not open the suppliers page")
	}
	click("back-settings")
	if hidden("drawer-scroll") || !hidden("providers-page") {
		t.Fatal("back did not return to settings")
	}
	click("open-about")
	if hidden("about-page") || !hidden("drawer-scroll") || hidden("check-update") || !hidden("install-update") {
		t.Fatal("about should show the version and update check before an update is found")
	}
	click("back-about-settings")
	if hidden("drawer-scroll") || !hidden("about-page") {
		t.Fatal("back from about did not return to settings")
	}
	click("settings-scrim")
	click("model-trigger")
	click("pick-model-custom")
	if hidden("panel") || hidden("provider-form") || !hidden("model-picker") {
		t.Fatal("custom model did not open the provider drawer")
	}
	for _, id := range []string{"protocol-claude", "protocol-gemini", "protocol-openai"} {
		click(id)
		node, ok := htmlui.NodeByID(world, page, id)
		if !ok {
			t.Fatal("missing protocol option", id)
		}
		markup, err := node.Serialize()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(markup, `aria-pressed="true"`) {
			t.Fatal("protocol option was not selected", markup)
		}
	}
	click("cancel-provider")
	if !hidden("panel") || hidden("model-picker") {
		t.Fatal("cancel did not return to the model picker")
	}
	click("model-close")
	click("open-history")
	click("open-settings")
	click("back-history")
	if hidden("history-page") || !hidden("drawer-scroll") {
		t.Fatal("back did not return to history")
	}
	click("open-settings")
	if hidden("panel") {
		t.Fatal("settings drawer did not open")
	}
	click("settings-scrim")
	if !hidden("panel") {
		t.Fatal("settings drawer did not close")
	}

	click("open-history")
	if hidden("history-page") || !hidden("drawer-scroll") {
		t.Fatal("reopened drawer must show history")
	}
	click("settings-scrim")
	click("attach")
	if hidden("attach-sheet") || hidden("attach-scrim") {
		t.Fatal("attachment menu did not open",
			"sheet", hidden("attach-sheet"), "scrim", hidden("attach-scrim"))
	}
	click("attach-scrim")
	if !hidden("attach-sheet") || !hidden("attach-scrim") {
		t.Fatal("attachment menu did not close on scrim click")
	}
}

func containsHidden(markup string) bool {
	tag, _, _ := strings.Cut(markup, ">")
	return strings.Contains(tag, " hidden")
}

// TestKeyboardReachesModule checks the Enter key path, which the missing scene
// behavior also blocked.
func TestKeyboardReachesModule(t *testing.T) {
	source := os.DirFS(".")
	plan, err := project.CompileProject(source, ".")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := OnixRegistry()
	if err != nil {
		t.Fatal(err)
	}
	world := ecs.NewWorld()
	runtime, err := module.New[OnixContentProfile](world, plan, registry, OnixModuleOptions(source))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := runtime.Manager().StartEntry(); err != nil {
		t.Fatal(err)
	}
	if err := htmlui.Sync(world); err != nil {
		t.Fatal(err)
	}
	var page ecs.Entity
	for entity := range world.Query[htmlui.Surface]().All {
		page = entity
	}
	state := input.NewState()
	world.InsertResource(state)
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](world)
	if err := ui.SyncSystem("").Run(world); err != nil {
		t.Fatal(err)
	}
	field, ok := htmlui.ControlByID(world, page, "prompt")
	if !ok {
		t.Fatal("missing prompt")
	}
	world.WriteMessage(scene.InputEvent{Entity: field, Kind: scene.InputEventPress})
	if err := ui.UpdateSystem("").Run(world); err != nil {
		t.Fatal(err)
	}
	if !state.TextInputConfig().Active {
		t.Fatal("tapping an empty prompt must start text input")
	}
	state.EndFrame()
	state.CommitText("你好 Oneach")
	if err := ui.UpdateSystem("").Run(world); err != nil {
		t.Fatal(err)
	}
	if got := htmlui.ControlValue(world, field); got != "你好 Oneach" {
		t.Fatalf("prompt contains %q", got)
	}
	reader := &ecs.MessageReader[htmlui.Event]{}
	for _, e := range reader.ReadInto(world, nil) {
		if err := runtime.HandleHTMLEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := runtime.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if isHidden(t, world, page, "send") {
		t.Fatal("typing must enable sending")
	}
	before := childCount(t, world, page, "messages")
	keyDown := func() {
		t.Helper()
		if err := runtime.HandleInput(scene.InputEvent{Kind: scene.InputEventKeyDown, Key: input.KeyEnter}); err != nil {
			t.Fatal(err)
		}
		if err := runtime.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	state.EndFrame()
	state.PressKey(input.KeyLeftShift)
	state.PressKey(input.KeyEnter)
	state.ReleaseKey(input.KeyLeftShift)
	keyDown()
	if err := ui.UpdateSystem("").Run(world); err != nil {
		t.Fatal(err)
	}
	if got := htmlui.ControlValue(world, field); got != "你好 Oneach\n" {
		t.Fatalf("Shift+Enter left prompt value %q", got)
	}
	if after := childCount(t, world, page, "messages"); after != before {
		t.Fatal("Shift+Enter sent the prompt")
	}
	state.ReleaseKey(input.KeyEnter)
	state.EndFrame()
	state.PressKey(input.KeyEnter)
	keyDown()
	if err := htmlui.Sync(world); err != nil {
		t.Fatal(err)
	}
	after := childCount(t, world, page, "messages")
	if after <= before {
		t.Fatalf("Enter did not reach the module: messages %d -> %d", before, after)
	}
}

func childCount(t *testing.T, world *ecs.World, page ecs.Entity, id string) int {
	t.Helper()
	node, ok := htmlui.NodeByID(world, page, id)
	if !ok {
		t.Fatal("missing node", id)
	}
	markup, err := node.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(markup, "<div")
}

// TestRealTapAtCoordinates drives the engine's pointer pipeline from hit
// testing through the module handler.
func TestRealTapAtCoordinates(t *testing.T) {
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var request struct {
			Method string
			ID     int
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case "server/discover":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32601,"message":"unknown method"}}`, request.ID)
		case "initialize":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"test","version":"1"},"capabilities":{"tools":{}}}}`, request.ID)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"lookup","inputSchema":{"type":"object"}}]}}`, request.ID)
		default:
			t.Errorf("unexpected MCP request: %s", request.Method)
		}
	}))
	t.Cleanup(mcp.Close)
	configDir := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", configDir)
	case "darwin":
		t.Setenv("HOME", configDir)
		configDir = filepath.Join(configDir, "Library", "Application Support")
	default:
		t.Setenv("XDG_CONFIG_HOME", configDir)
	}
	settingsDir := filepath.Join(configDir, "oneach")
	if err := os.MkdirAll(settingsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	channels := []string{`{"id":"test","name":"测试供应商","protocol":"openai-responses","baseUrl":"https://example.com/v1","model":"test-model","models":["test-model"],"enabled":true}`}
	for i := range 12 {
		channels = append(channels, fmt.Sprintf(`{"id":"other-%d","name":"备用供应商 %d","model":"fallback-model","enabled":%t}`, i, i, i == 0))
	}
	historyDir := filepath.Join(settingsDir, "history")
	if err := os.MkdirAll(historyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	for i := range 20 {
		updated := now.Add(-time.Duration(i) * time.Second).Format(time.RFC3339)
		record := fmt.Sprintf("{\"type\":\"meta\",\"version\":1,\"updated\":%q}\n{\"type\":\"message\",\"id\":\"0\",\"role\":\"user\",\"text\":\"聊天 %d\"}\n", updated, i)
		if err := os.WriteFile(filepath.Join(historyDir, fmt.Sprintf("fixture-%d.jsonl", i)), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settingsPath := filepath.Join(settingsDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"channels":[`+strings.Join(channels, ",")+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	source := os.DirFS(".")
	plan, err := project.CompileProject(source, ".")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := OnixRegistry()
	if err != nil {
		t.Fatal(err)
	}
	world := ecs.NewWorld()
	const width, height = 420, 900
	world.InsertResource(scene.ViewportSize{Width: width, Height: height})
	clock := scene.NewTime()
	world.InsertResource(clock)
	camera := scene.SpawnCamera2D(world)
	world.GetMut[scene.Camera](camera).UpdateViewport(width, height)
	if err := scene.SyncGlobalTransformSystem("").Run(world); err != nil {
		t.Fatal(err)
	}
	state := input.NewState()
	world.InsertResource(state)
	ui.RegisterRuntimeFeature[ui.HTMLRenderer](world)
	runtime, err := module.New[OnixContentProfile](world, plan, registry, OnixModuleOptions(source))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := runtime.Manager().StartEntry(); err != nil {
		t.Fatal(err)
	}
	if err := ui.Sync(world); err != nil {
		t.Fatal(err)
	}
	runtime.SyncScopes()
	var page ecs.Entity
	for entity := range world.Query[htmlui.Surface]().All {
		page = entity
	}
	if page == 0 {
		t.Fatal("project has no HTML surface")
	}

	var touches ecs.MessageReader[scene.InputEvent]
	var clicks ecs.MessageReader[htmlui.Event]
	frame := func() {
		t.Helper()
		if err := scene.SyncUIGlobalTransformSystem("").Run(world); err != nil {
			t.Fatal(err)
		}
		if err := scene.DispatchInputEvents2DSystem("").Run(world); err != nil {
			t.Fatal(err)
		}
		if err := ui.UpdateSystem("").Run(world); err != nil {
			t.Fatal(err)
		}
		for _, event := range touches.ReadInto(world, nil) {
			if err := runtime.HandleInput(event); err != nil {
				t.Fatal(err)
			}
		}
		for _, event := range clicks.ReadInto(world, nil) {
			if err := runtime.HandleHTMLEvent(event); err != nil {
				t.Fatal(err)
			}
		}
		if err := runtime.Dispatch(); err != nil {
			t.Fatal(err)
		}
		if err := runtime.UpdateFrame(clock.DeltaSeconds()); err != nil {
			t.Fatal(err)
		}
		if err := scene.UIScrollSystem("").Run(world); err != nil {
			t.Fatal(err)
		}
		if err := ui.Sync(world); err != nil {
			t.Fatal(err)
		}
		if err := (ecs.SystemConfig{Name: "sync_text_field_caret_style", System: syncTextFieldCaretStyle}).Run(world); err != nil {
			t.Fatal(err)
		}
		if err := ui.SyncAfterLayout(world); err != nil {
			t.Fatal(err)
		}
		runtime.SyncScopes()
		state.EndFrame()
	}
	tapAt := func(x, y float64) {
		t.Helper()
		state.TouchStart(x, y)
		frame()
		state.TouchEnd(x, y)
		frame()
	}
	advance := func(delta time.Duration) {
		t.Helper()
		clock.Set(delta, clock.Elapsed+delta, clock.Frame+1)
		frame()
	}
	overlayPosition := func(id string, fromLeft bool) float32 {
		t.Helper()
		if err := scene.SyncUIGlobalTransformSystem("").Run(world); err != nil {
			t.Fatal(err)
		}
		entity, ok := htmlui.ControlByID(world, page, id)
		if !ok {
			t.Fatal("missing control", id)
		}
		transform, ok := world.Get[scene.UIGlobalTransform](entity)
		if !ok {
			t.Fatal("missing transform for", id)
		}
		if fromLeft {
			return -transform.Matrix[12]
		}
		return transform.Matrix[13]
	}
	checkEntrance := func(id string, fromLeft bool) {
		t.Helper()
		start := overlayPosition(id, fromLeft)
		advance(40 * time.Millisecond)
		middle := overlayPosition(id, fromLeft)
		advance(300 * time.Millisecond)
		end := overlayPosition(id, fromLeft)
		if !(start > middle && middle > end) || htmlui.Animating(world) {
			t.Fatalf("%s entrance positions (start, middle, end) = %v, %v, %v", id, start, middle, end)
		}
	}
	checkExit := func(id string, toLeft bool) {
		t.Helper()
		start := overlayPosition(id, toLeft)
		advance(60 * time.Millisecond)
		middle := overlayPosition(id, toLeft)
		advance(80 * time.Millisecond)
		end := overlayPosition(id, toLeft)
		if !(start < middle && middle < end) || !htmlui.Animating(world) {
			t.Fatalf("%s exit positions (start, middle, end) = %v, %v, %v", id, start, middle, end)
		}
		advance(60 * time.Millisecond)
	}
	center := func(id string) (float64, float64) {
		t.Helper()
		// Bounds returns the layout position before animation transforms.
		if htmlui.Animating(world) {
			advance(300 * time.Millisecond)
		}
		node, ok := htmlui.NodeByID(world, page, id)
		if !ok {
			t.Fatal("missing node", id)
		}
		b, ok := node.Bounds()
		if !ok {
			t.Fatal("no bounds for", id)
		}
		return float64(b.X + b.Width/2), float64(b.Y + b.Height/2)
	}
	tap := func(id string) {
		t.Helper()
		tapAt(center(id))
	}
	swipe := func(id string, dx, dy float64) {
		t.Helper()
		x, y := center(id)
		state.TouchStart(x, y)
		frame()
		state.TouchMove(x+dx, y+dy)
		frame()
		state.TouchEnd(x+dx, y+dy)
		frame()
	}

	checkCaret := func(id string, want graphics.ColorRGBA) {
		t.Helper()
		field, ok := htmlui.ControlByID(world, page, id)
		if !ok {
			t.Fatal("missing control", id)
		}
		for _, row := range world.Query2[htmlui.ControlVisual, scene.UIShape2D[scene.UIBackground]]().All {
			visual := row.A.Ref()
			if visual.Control == field && visual.Kind == htmlui.ControlVisualCaret && !visual.Selection {
				if color := row.B.Ref().Shape.Fill; color != want {
					t.Fatalf("%s caret color = %+v, want %+v", id, color, want)
				}
				return
			}
		}
		t.Fatal("missing caret visual for", id)
	}
	checkTheme := func(theme, icon, settingsIcon, label string, caretColor graphics.ColorRGBA) {
		t.Helper()
		for _, expected := range []struct{ id, attribute, value string }{
			{"app", "data-theme", theme},
			{"theme-icon", "src", "icon://" + icon},
			{"settings-icon", "src", "icon://" + settingsIcon},
			{"theme-toggle", "aria-label", label},
		} {
			node, _ := htmlui.NodeByID(world, page, expected.id)
			if value, ok := node.Attribute(expected.attribute); !ok || value != expected.value {
				t.Fatalf("%s %s = %q, want %q", expected.id, expected.attribute, value, expected.value)
			}
		}
		checkCaret("prompt", caretColor)
	}
	darkCaret := ui.DefaultTheme().Text
	checkTheme("dark", "sun", "settings", "切换到亮色主题", darkCaret)
	tapAt(34, 26)
	if isHidden(t, world, page, "panel") {
		t.Fatal("the top-left history button did not open the drawer")
	}
	settingsX, settingsY := center("open-settings")
	themeX, themeY := center("theme-toggle")
	if settingsX >= themeX || settingsY != themeY || themeY < height-60 {
		t.Fatalf("settings (%v, %v) and theme (%v, %v) must share the drawer footer", settingsX, settingsY, themeX, themeY)
	}
	tap("theme-toggle")
	lightCaret := graphics.ColorFromRGB(0x18, 0x22, 0x34)
	checkTheme("light", "moon", "settings-light", "切换到暗色主题", lightCaret)
	if saved, err := os.ReadFile(settingsPath); err != nil || !strings.Contains(string(saved), `"lightTheme": true`) {
		t.Fatalf("light theme was not saved: %v", err)
	}
	tap("theme-toggle")
	checkTheme("dark", "sun", "settings", "切换到亮色主题", darkCaret)
	tap("chat-fixture-0")
	if !isHidden(t, world, page, "empty") {
		t.Fatal("selecting history did not open the saved conversation")
	}
	tapAt(width-34, 26)
	if isHidden(t, world, page, "empty") {
		t.Fatal("the top-right new chat button did not open a blank conversation")
	}

	if !isHidden(t, world, page, "attach-sheet") {
		t.Fatal("menu must start hidden")
	}
	tap("attach")
	if isHidden(t, world, page, "attach-sheet") {
		t.Fatal("a real tap on + did not open the menu")
	}
	checkEntrance("attach-image", false)
	tap("messages")
	checkExit("attach-image", false)
	if !isHidden(t, world, page, "attach-sheet") || !isHidden(t, world, page, "attach-scrim") {
		t.Fatal("a tap in the chat area did not close the attachment menu")
	}
	tap("attach")
	checkEntrance("attach-image", false)
	tap("open-history")
	tapAt(34, 26)
	advance(200 * time.Millisecond)
	if !isHidden(t, world, page, "attach-sheet") || !isHidden(t, world, page, "panel") {
		t.Fatal("a tap over the history button must only dismiss the attachment menu")
	}
	tap("approval-trigger")
	tap("approval-allow-all")
	icon, _ := htmlui.NodeByID(world, page, "approval-icon")
	if src, _ := icon.Attribute("src"); src != "icon://shield-orange" || !isHidden(t, world, page, "approval-menu") {
		t.Fatal("tapping Allow All did not update the shield and close the menu")
	}
	tap("approval-trigger")
	tap("messages")
	checkExit("approval-ask", false)
	if !isHidden(t, world, page, "approval-menu") || !isHidden(t, world, page, "approval-scrim") {
		t.Fatal("a tap in the chat area did not close the approval menu")
	}
	tap("open-history")
	if isHidden(t, world, page, "panel") {
		t.Fatal("a real tap on the menu button did not open the drawer")
	}
	checkEntrance("drawer-grab", true)
	swipe("drawer-grab", -200, 0)
	if !isHidden(t, world, page, "panel") {
		t.Fatal("dragging the history handle left did not close the drawer")
	}
	tap("open-history")
	advance(50 * time.Millisecond)
	partial := overlayPosition("drawer-grab", true)
	tapAt(width-8, height/2)
	if got := overlayPosition("drawer-grab", true); got != partial {
		t.Fatalf("interrupting history entrance jumped from %v to %v", partial, got)
	}
	checkExit("drawer-grab", true)
	if !isHidden(t, world, page, "panel") {
		t.Fatal("tapping to the right of history did not dismiss the drawer")
	}
	tap("open-history")
	const chatRow, deleteChat = "chat-fixture-0", "history-delete-fixture-0"
	swipe(chatRow, -10, -28)
	historyScroll, _ := htmlui.NodeByID(world, page, "history-scroll")
	historyArea, _ := historyScroll.ScrollContainer()
	if offset, ok := scene.GetUIScrollOffset(world, historyArea); !ok || offset.Y() >= 0 {
		t.Fatal("a vertical drag must scroll the chat list")
	}
	if !isHidden(t, world, page, deleteChat) || isHidden(t, world, page, "history-page") {
		t.Fatal("scrolling must keep the chat list open with delete hidden")
	}
	state.MoveMouse(center(chatRow))
	state.ScrollMouse(0, 10)
	frame()
	swipe(chatRow, -64, -12)
	if isHidden(t, world, page, deleteChat) || isHidden(t, world, page, "history-page") {
		t.Fatal("a mostly horizontal swipe must reveal chat deletion")
	}
	if offset, _ := scene.GetUIScrollOffset(world, historyArea); offset.Y() != 0 {
		t.Fatal("the horizontal swipe moved the chat list vertically")
	}
	deleteButton, _ := htmlui.NodeByID(world, page, deleteChat)
	openBounds, ok := deleteButton.Bounds()
	if !ok || openBounds.Width != 76 {
		t.Fatalf("fully opened delete button bounds = %+v, want width 76", openBounds)
	}
	x, y := center(chatRow)
	state.TouchStart(x, y)
	frame()
	for _, dx := range []float32{20, 46, 64} {
		state.TouchMove(x+float64(dx), y)
		frame()
		bounds, ok := deleteButton.Bounds()
		if !ok || bounds.Width != openBounds.Width-dx || bounds.X+bounds.Width != openBounds.X+openBounds.Width {
			t.Fatalf("delete button bounds after dragging right %v px = %+v, want width %v and a fixed right edge", dx, bounds, openBounds.Width-dx)
		}
	}
	state.TouchEnd(x+64, y)
	frame()
	if !isHidden(t, world, page, deleteChat) || isHidden(t, world, page, "history-page") {
		t.Fatal("swiping right must close the chat deletion action")
	}
	swipe(chatRow, -64, 0)
	tap(deleteChat)
	if _, exists := htmlui.NodeByID(world, page, chatRow); exists {
		t.Fatal("tapping the revealed action must remove the swiped chat")
	}
	if _, err := os.Stat(filepath.Join(historyDir, "fixture-0.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("deleted chat file still exists, stat error = %v", err)
	}
	if _, exists := htmlui.NodeByID(world, page, "chat-fixture-1"); !exists {
		t.Fatal("deleting the swiped chat must preserve other chats")
	}
	tap("theme-toggle")
	tap("open-settings")
	tap("open-providers")
	if isHidden(t, world, page, "providers-page") {
		t.Fatal("a real tap on suppliers did not open its page")
	}
	tap("provider-toggle-test")
	if isHidden(t, world, page, "providers-page") || !isHidden(t, world, page, "provider-form") {
		t.Fatal("toggling the provider must keep the list open")
	}
	providerSwitch, ok := htmlui.NodeByID(world, page, "provider-toggle-test")
	if checked, _ := providerSwitch.Attribute("aria-checked"); !ok || checked != "false" {
		t.Fatalf("provider switch after tap = %q, want false", checked)
	}
	tap("entry-name")
	if isHidden(t, world, page, "provider-form") {
		t.Fatal("tapping the provider name did not open the edit form")
	}
	name, ok := htmlui.ControlByID(world, page, "provider-name")
	if !ok || htmlui.ControlValue(world, name) != "测试供应商" {
		t.Fatal("edit form did not load the selected provider")
	}
	tap("base-url")
	checkCaret("base-url", lightCaret)
	checkResponse := func(want string) {
		t.Helper()
		openAI, _ := htmlui.NodeByID(world, page, "protocol-openai")
		if pressed, _ := openAI.Attribute("aria-pressed"); pressed != "true" {
			t.Fatal("the OpenAI tab must be selected")
		}
		if isHidden(t, world, page, "provider-response") {
			t.Fatal("the Response switch must be visible for OpenAI")
		}
		response, _ := htmlui.NodeByID(world, page, "provider-response")
		if checked, _ := response.Attribute("aria-checked"); checked != want {
			t.Fatalf("Response switch = %q, want %q", checked, want)
		}
	}
	checkResponse("true")
	tap("cancel-provider")
	if !isHidden(t, world, page, "provider-delete-test") {
		t.Fatal("delete must start hidden")
	}
	swipe("provider-edit-test", -10, -20)
	if !isHidden(t, world, page, "provider-delete-test") || !isHidden(t, world, page, "provider-form") {
		t.Fatal("a vertical drag must neither reveal delete nor edit the provider")
	}
	providersPage, _ := htmlui.NodeByID(world, page, "providers-page")
	scrollArea, _ := providersPage.ScrollContainer()
	if offset, ok := scene.GetUIScrollOffset(world, scrollArea); !ok || offset.Y() >= 0 {
		t.Fatal("a vertical drag must scroll the provider list")
	}
	state.MoveMouse(center("provider-edit-test"))
	state.ScrollMouse(0, 10)
	frame()
	swipe("provider-edit-test", -64, 0)
	if isHidden(t, world, page, "provider-delete-test") || !isHidden(t, world, page, "provider-form") {
		t.Fatal("swiping left must reveal delete and keep the list open")
	}
	swipe("provider-delete-test", -20, 0)
	if isHidden(t, world, page, "provider-delete-test") {
		t.Fatal("dragging the delete button must leave the provider in the list")
	}
	swipe("provider-edit-test", 64, 0)
	if !isHidden(t, world, page, "provider-delete-test") || !isHidden(t, world, page, "provider-form") {
		t.Fatal("swiping right must hide delete and keep the list open")
	}
	swipe("provider-toggle-test", -64, 0)
	if isHidden(t, world, page, "provider-delete-test") {
		t.Fatal("swiping from the switch must reveal delete")
	}
	if checked, _ := providerSwitch.Attribute("aria-checked"); checked != "false" {
		t.Fatal("swiping from the switch must not toggle the provider")
	}
	tap("provider-delete-test")
	if _, exists := htmlui.NodeByID(world, page, "provider-edit-test"); exists {
		t.Fatal("tapping delete must remove the selected provider")
	}
	if _, exists := htmlui.NodeByID(world, page, "provider-edit-other-0"); !exists {
		t.Fatal("deleting a provider must preserve other providers")
	}
	saved, err := os.ReadFile(settingsPath)
	if err != nil || strings.Contains(string(saved), `"id": "test"`) || !strings.Contains(string(saved), `"activeChannel": "other-0"`) {
		t.Fatalf("deletion was not saved: %s, %v", saved, err)
	}
	tap("back-settings")
	if _, exists := htmlui.NodeByID(world, page, "open-mcp"); exists {
		t.Fatal("standalone MCP entry is still present")
	}
	tap("open-plugins")
	if isHidden(t, world, page, "plugins-page") || !isHidden(t, world, page, "drawer-scroll") {
		t.Fatal("tapping plugins did not open the plugin list")
	}
	addPlugin, _ := htmlui.NodeByID(world, page, "open-plugin-form")
	if label, ok := addPlugin.Attribute("aria-label"); !ok || label != "添加插件" {
		t.Fatal("the icon-only add button needs an accessible name")
	}
	tap("open-plugin-form")
	if isHidden(t, world, page, "plugin-form") || isHidden(t, world, page, "plugin-mcp-fields") || !isHidden(t, world, page, "plugin-package-fields") {
		t.Fatal("add plugin form did not default to MCP")
	}
	savePlugin, _ := htmlui.NodeByID(world, page, "save-plugin")
	saveBounds, ok := savePlugin.Bounds()
	if !ok {
		t.Fatal("missing bounds for the plugin form action")
	}
	checkPluginValidation := func(message string) {
		t.Helper()
		tap("save-plugin")
		status, _ := htmlui.NodeByID(world, page, "plugin-form-status")
		if markup, err := status.Serialize(); err != nil || !strings.Contains(markup, message) {
			t.Fatalf("plugin form did not show %q: %s (%v)", message, markup, err)
		}
		statusBounds, statusOK := status.Bounds()
		currentBounds, currentOK := savePlugin.Bounds()
		if !statusOK || !currentOK || statusBounds.Y+statusBounds.Height > currentBounds.Y || currentBounds.Y != saveBounds.Y {
			t.Fatal("validation should appear above the fixed plugin form action")
		}
	}
	checkPluginValidation("请填写 MCP 名称和地址。")
	tap("plugin-type-package")
	if isHidden(t, world, page, "plugin-package-fields") || !isHidden(t, world, page, "plugin-mcp-fields") {
		t.Fatal("selecting package did not switch the form fields")
	}
	checkPluginValidation("请填写插件包地址。")
	tap("back-plugins")
	if !isHidden(t, world, page, "plugin-form") || isHidden(t, world, page, "plugins-page") {
		t.Fatal("returning from the plugin form did not open the list")
	}
	tap("open-plugin-form")
	for id, value := range map[string]string{"mcp-name": "天气", "mcp-url": mcp.URL} {
		if err := runtime.HandleHTMLEvent(htmlui.Event{Entity: page, ID: id, Kind: htmlui.EventInput, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	frame()
	tap("save-plugin")
	pluginList, _ := htmlui.NodeByID(world, page, "plugin-list")
	for deadline := time.Now().Add(3 * time.Second); ; {
		markup, err := pluginList.Serialize()
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("plugin tools did not load: %s (%v)", markup, err)
		}
		if strings.Contains(markup, "1 个工具") {
			break
		}
		if err := runtime.Update(0.016); err != nil {
			t.Fatal(err)
		}
		frame()
		time.Sleep(time.Millisecond)
	}
	listMarkup, err := pluginList.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(listMarkup, `id="plugin-toggle-`)
	key, _, _ := strings.Cut(after, `"`)
	if !found || key == "" {
		t.Fatal("missing plugin toggle", listMarkup)
	}
	tap("plugin-toggle-" + key)
	if markup, err := pluginList.Serialize(); err != nil || !strings.Contains(markup, "已停用") {
		t.Fatalf("plugin did not stop: %s (%v)", markup, err)
	}
	tap("plugin-toggle-" + key)
	if markup, err := pluginList.Serialize(); err != nil || !strings.Contains(markup, "正在连接") {
		t.Fatalf("plugin did not start again: %s (%v)", markup, err)
	}
	tap("back-plugin-settings")
	if !isHidden(t, world, page, "plugins-page") || isHidden(t, world, page, "drawer-scroll") {
		t.Fatal("returning from plugins did not open settings")
	}
	tapAt(16, 24)
	checkExit("drawer-grab", false)
	if !isHidden(t, world, page, "panel") {
		t.Fatal("a tap above the drawer did not dismiss it")
	}
	tap("model-trigger")
	checkEntrance("model-close", false)
	tapAt(6, height/2)
	checkExit("model-close", false)
	if !isHidden(t, world, page, "model-picker") {
		t.Fatal("tapping beside the model dialog did not dismiss it")
	}
	tap("model-trigger")
	tap("pick-model-custom")
	if isHidden(t, world, page, "provider-form") {
		t.Fatal("a real tap on custom model did not open the bottom drawer")
	}
	checkResponse("false")
	protocolTabs := []string{"protocol-openai", "protocol-claude", "protocol-gemini"}
	_, rowY := center(protocolTabs[0])
	previousX := -1.0
	for _, id := range protocolTabs {
		x, y := center(id)
		if y != rowY || x <= previousX || x >= width {
			t.Fatalf("%s is outside the visible protocol row at (%v, %v)", id, x, y)
		}
		previousX = x
		tapAt(x, y)
		node, _ := htmlui.NodeByID(world, page, id)
		if selected, _ := node.Attribute("aria-pressed"); selected != "true" {
			t.Fatalf("tapping %s did not select it", id)
		}
		if hidden := isHidden(t, world, page, "provider-response"); hidden != (id != "protocol-openai") {
			t.Fatalf("unexpected Response switch visibility for %s", id)
		}
	}
	tap("protocol-openai")
	position := func(id string) float32 {
		t.Helper()
		node, ok := htmlui.NodeByID(world, page, id)
		if !ok {
			t.Fatal("missing node", id)
		}
		bounds, ok := node.Bounds()
		if !ok {
			t.Fatal("no bounds for", id)
		}
		return bounds.Y
	}
	previous := position("provider-title")
	for _, id := range []string{"provider-name", "base-url", "api-key", "provider-response", "fetch-models", "provider-footer"} {
		y := position(id)
		if y <= previous {
			t.Fatalf("%s is at %v, after previous field at %v", id, y, previous)
		}
		previous = y
	}
	if !isHidden(t, world, page, "provider-status") {
		t.Fatal("the empty form status should be hidden")
	}
	tap("api-key")
	checkCaret("api-key", lightCaret)
	keyField, ok := htmlui.ControlByID(world, page, "api-key")
	if config := state.TextInputConfig(); !ok || !config.Active || config.Kind != input.TextInputText {
		t.Fatal("API key did not request a text keyboard")
	}
	if field := world.GetRef[ui.TextField](keyField); field == nil || !field.Focused || !field.Password {
		t.Fatal("API key did not focus a masked text field")
	}
	const sampleKey = "sk-Test_29.a+/="
	state.CommitText(sampleKey)
	frame()
	if htmlui.ControlValue(world, keyField) != sampleKey {
		t.Fatal("API key did not preserve letters, digits and punctuation")
	}
	tap("save-provider")
	if isHidden(t, world, page, "provider-status") || position("provider-status") >= position("save-provider") {
		t.Fatal("a validation message should appear above the save button")
	}
	tap("provider-response")
	checkResponse("true")
	if !isHidden(t, world, page, "provider-status") {
		t.Fatal("changing the protocol should clear the form status")
	}
	tap("protocol-openai")
	checkResponse("true")
	tap("provider-response")
	checkResponse("false")
	tap("cancel-provider")
	if !isHidden(t, world, page, "panel") || isHidden(t, world, page, "model-picker") {
		t.Fatal("a real tap on cancel did not dismiss the drawer")
	}

}

func isHidden(t *testing.T, world *ecs.World, page ecs.Entity, id string) bool {
	t.Helper()
	node, ok := htmlui.NodeByID(world, page, id)
	if !ok {
		t.Fatal("missing node", id)
	}
	markup, err := node.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return containsHidden(markup)
}

func TestNestedOverlayExit(t *testing.T) {
	dir := workspaceTestDir(t)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("note"), 0600); err != nil {
		t.Fatal(err)
	}
	h := newDragHarness(t)
	clock := scene.NewTime()
	h.world.InsertResource(clock)
	advance := func(delta time.Duration) {
		t.Helper()
		clock.Set(delta, clock.Elapsed+delta, clock.Frame+1)
		if err := h.runtime.UpdateFrame(clock.DeltaSeconds()); err != nil {
			t.Fatal(err)
		}
		h.pump()
	}
	dismiss := func(scrim, overlay, parent string) {
		t.Helper()
		advance(300 * time.Millisecond)
		h.click(scrim)
		advance(0)
		advance(90 * time.Millisecond)
		if h.hidden(overlay) || !htmlui.Animating(h.world) {
			t.Fatalf("%s did not animate out", overlay)
		}
		advance(100 * time.Millisecond)
		if !h.hidden(overlay) || h.hidden(parent) || h.hidden("panel") {
			t.Fatalf("closing %s should leave %s open", overlay, parent)
		}
	}
	h.click("open-providers")
	h.click("open-provider-form")
	dismiss("settings-scrim", "provider-form", "providers-page")
	h.click("back-settings")
	h.click("open-plugins")
	h.click("open-plugin-form")
	dismiss("settings-scrim", "plugin-form", "plugins-page")
	h.click("back-plugin-settings")
	h.click("back-history")
	h.click("open-workspace")
	h.click("ws-more-0")
	dismiss("ws-menu-scrim", "ws-menu", "ws-browser")
	h.click("ws-create")
	dismiss("settings-scrim", "ws-form", "ws-browser")
}
