package chat

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/graphics"
	graphicspng "github.com/onix-engine/onix/graphics/codec/png"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/project"
	htmlui "github.com/onix-engine/onix/ui/html"
)

type streamPNGDecoder struct{}

func (streamPNGDecoder) DecodeImage(data []byte, name string, options graphics.TextureOptions) (*graphics.Texture, error) {
	if ext := graphics.ImageExtension(name); ext != graphicspng.Extension {
		return nil, graphics.UnsupportedImageFormat(ext)
	}
	return graphicspng.Decode(data, options)
}

// Run against the real templates and layout, with an isolated settings store.
func newStreamingChat(t testing.TB) (*Mod, htmlui.Node) {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "HOME", "AppData"} {
		t.Setenv(key, dir)
	}
	source := os.DirFS("../..")
	plan, err := project.CompileProject(source, ".")
	if err != nil {
		t.Fatal(err)
	}
	var registry module.Registry
	var m *Mod
	if err := registry.RegisterMod("resources/chat", func() Mod { return Mod{} }, module.Lifecycle[Mod]{
		Install: func(c *module.Context, instance *Mod) error {
			m = instance
			return m.Install(c)
		},
		Destroy: func(c *module.Context, instance *Mod) error { return instance.Destroy(c) },
	}); err != nil {
		t.Fatal(err)
	}
	type mainScene struct{}
	if err := registry.RegisterScene("main.json", func() mainScene { return mainScene{} }, module.Lifecycle[mainScene]{
		Install: func(*module.Context, *mainScene) error { return nil },
	}); err != nil {
		t.Fatal(err)
	}
	type profile = module.WithContent[module.WithContent[module.Render2D, module.LayoutContent], module.HTMLContent]
	world := ecs.NewWorld()
	runtime, err := module.New[profile](world, plan, registry, module.Options{Source: source, Resources: project.ImageFeature[streamPNGDecoder]{}})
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
	m.active.Messages = []message{{Role: "assistant", Parts: []messagePart{{kind: partText}}}}
	m.active.cancel = func() {}
	m.renderTranscript()
	for page := range world.Query[htmlui.Surface]().All {
		if transcript, ok := htmlui.NodeByID(world, page, "transcript"); ok {
			return m, transcript
		}
	}
	t.Fatal("missing transcript")
	return nil, htmlui.Node{}
}

func TestStreamingMarkdownMatchesFullRender(t *testing.T) {
	m, transcript := newStreamingChat(t)
	full, fullTranscript := newStreamingChat(t)
	full.active.cancel = nil
	// Retained links keep their IDs while a fresh render allocates new ones.
	linkID := regexp.MustCompile(`id="web-link-[0-9]+"`)
	snapshot := func(m *Mod, transcript htmlui.Node) (string, string) {
		t.Helper()
		if err := m.context.Content().SyncHTML(); err != nil {
			t.Fatal(err)
		}
		markup, err := transcript.Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return linkID.ReplaceAllString(markup, `id="web-link-#"`), m.messageText[m.answerView.parts[0].row]
	}
	for _, fragment := range []string{
		"# 标题\n\n参见 [example][ref]。\n\n正文", "内容", " 🔥", " **加粗", "**",
		"\n\n[ref]: https://example.com\n\n标题", "\n---",
		"\n\n| 甲 | 乙 |", "\n| --- | --- |\n| 1 | 2 |", "\n| 3 | 4 |",
		"\n\n- [x] 完成\n- 待办", "\n\n```go\nvar x", " = 5\n```\n\n", "末尾",
	} {
		m.applyDelta(workerResult{chat: m.active, text: fragment})
		m.renderAnswer(m.active)
		got, text := snapshot(m, transcript)
		full.active.Messages[0].Parts[0].text = m.active.Messages[0].Parts[0].text
		full.renderAnswer(full.active)
		want, plain := snapshot(full, fullTranscript)
		if got != want || text != plain {
			t.Fatalf("after %q, got %q (%s), want %q (%s)", fragment, text, got, plain, want)
		}
	}
}

func BenchmarkStreamMarkdown(b *testing.B) {
	m, _ := newStreamingChat(b)
	text := strings.Repeat("## 小结\n\n这是一个包含一些 **加粗字** 和 [链接](https://example.com/) 的段落。\n\n- item 1\n- item 2\n\n", 20)
	m.applyDelta(workerResult{chat: m.active, text: text})
	m.renderAnswer(m.active)
	if err := m.context.Content().SyncHTML(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.active.Messages[0].Parts[0].text = text + strings.Repeat("abc", i%20+1)
		m.renderAnswer(m.active)
		if err := m.context.Content().SyncHTML(); err != nil {
			b.Fatal(err)
		}
	}
}
