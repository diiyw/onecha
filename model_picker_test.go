package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestGroupedModelPicker(t *testing.T) {
	dir := modelContextConfigDir(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const settings = `{"channels":[
		{"id":"one","name":"SH","enabled":true,"protocol":"openai","model":"cn:deepseek-v4.1-flash",
		 "models":["custom","cn:deepseek-v4.1-flash","cn:hy4flash-free","gpt-4o","cn:deepseek-v4-pro","cn:hunyuan-image-alpha","cn:hy4std"]},
		{"id":"off","name":"Disabled","enabled":false,"models":["gpt-4o"]},
		{"id":"two","name":"HK","enabled":true,"protocol":"openai","effort":"minimal","models":["gpt-4o","proxy/DeepSeek-V4.1-Flash"]}
	]}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newDragHarness(t)
	h.click("settings-scrim")
	h.click("model-trigger")
	markup := func(id string) string {
		t.Helper()
		node, ok := htmlui.NodeByID(h.world, h.page, id)
		if !ok {
			t.Fatal("missing", id)
		}
		value, err := node.Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	search := func(query string) {
		t.Helper()
		if err := h.runtime.HandleHTMLEvent(htmlui.Event{Entity: h.page, ID: "model-search", Kind: htmlui.EventInput, Value: query}); err != nil {
			t.Fatal(err)
		}
		h.pump()
	}
	if !strings.Contains(markup("model-trigger"), `src="provider://deepseek"`) {
		t.Fatal("composer did not restore the active model logo", markup("model-trigger"))
	}
	list := markup("model-list")
	if strings.Contains(list, "Disabled") || strings.Count(list, ">DeepSeek<") != 1 || strings.Contains(list, "aria-expanded") {
		t.Fatal("unexpected groups", list)
	}
	for _, want := range []string{
		`src="provider://deepseek"`, ">DeepSeek<", "cn:deepseek-v4.1-flash · SH", "cn:deepseek-v4-pro · SH", "proxy/DeepSeek-V4.1-Flash · HK",
		`src="provider://tencent"`, ">Hunyuan<", "cn:hy4flash-free · SH", "cn:hunyuan-image-alpha · SH", "cn:hy4std · SH",
		`src="provider://openai"`, ">GPT<", "gpt-4o · SH", "gpt-4o · HK",
		`src="icon://model"`, ">其他模型<", "custom · SH",
	} {
		var found bool
		_, list, found = strings.Cut(list, want)
		if !found {
			t.Fatalf("missing or out of order %q in %s", want, markup("model-list"))
		}
	}
	results, _ := htmlui.NodeByID(h.world, h.page, "model-results")
	flash, pro := markup("pick-model-0"), markup("pick-model-1")
	if !strings.Contains(flash, "icon://model-image") || !strings.Contains(flash, "icon://model-reasoning") ||
		strings.Contains(pro, "icon://model-image") || !strings.Contains(pro, "icon://model-text") {
		t.Fatal("incorrect model-specific capabilities", flash, pro)
	}
	if strings.Contains(markup("pick-model-4"), "model-capabilities") || strings.Contains(markup("pick-model-8"), "model-capabilities") {
		t.Fatal("unlisted models inherited capabilities")
	}
	area, ok := results.ScrollContainer()
	if !ok {
		t.Fatal("expected scrollable model results")
	}
	h.world.GetMut[scene.UIScroll](area).Position[1] = -48
	search("sh")
	if y := h.world.GetRef[scene.UIScroll](area).Position.Y(); y != 0 {
		t.Fatalf("filtered list still scrolled to %v", y)
	}
	search("no-such-model")
	if !strings.Contains(markup("model-empty"), "未找到匹配的模型") || strings.Contains(markup("model-list"), "<section") {
		t.Fatal("empty search left groups behind")
	}
	search("  GpT-4O ")
	if strings.Contains(markup("model-list"), "DeepSeek") || !strings.Contains(markup("pick-model-1"), "gpt-4o · HK") {
		t.Fatal("unexpected filtered choices", markup("model-list"))
	}
	h.click("pick-model-1")
	if !strings.Contains(markup("model-trigger"), `src="provider://openai"`) {
		t.Fatal("composer did not switch logos with the model", markup("model-trigger"))
	}
	if strings.Contains(markup("model-efforts"), "model-effort-minimal") ||
		!strings.Contains(markup("model-effort-low"), `aria-pressed="true"`) ||
		!strings.Contains(markup("model-effort-xhigh"), "极高") {
		t.Fatal("unexpected effort options", markup("model-efforts"))
	}
	h.click("model-effort-xhigh")
	if !strings.Contains(markup("effort-label"), "极高") || !h.hidden("model-picker") {
		t.Fatal("failed to select extra high effort", markup("model-trigger"))
	}
	h.click("model-trigger")
	search("gpt")
	if !strings.Contains(markup("pick-model-1"), `aria-pressed="true"`) || !strings.Contains(markup("pick-model-0"), `aria-pressed="false"`) {
		t.Fatal("wrong provider selected", markup("model-list"))
	}
	search("custom")
	h.click("pick-model-0")
	if trigger := markup("model-trigger"); !strings.Contains(trigger, `src="icon://model"`) || strings.Contains(trigger, "provider-logo") {
		t.Fatal("custom model retained a provider logo", trigger)
	}
}
