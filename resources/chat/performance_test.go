package chat

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDeltaPartsAndRetry(t *testing.T) {
	var m Mod
	chat := &conversation{Messages: []message{{Role: "assistant"}}}
	m.applyDelta(workerResult{chat: chat, reasoning: "思"})
	m.applyDelta(workerResult{chat: chat, reasoning: "考", text: "一"})
	m.applyDelta(workerResult{chat: chat, text: "二"})
	m.applyResult(workerResult{chat: chat, kind: "round-start"})
	m.applyDelta(workerResult{chat: chat, text: "discard"})
	m.restartRound(chat)
	m.applyDelta(workerResult{chat: chat, reasoning: "again", text: "三"})
	got := chat.Messages[0]
	want := []messagePart{
		{kind: partReasoning, text: "思考"}, {kind: partText, text: "一二"},
		{kind: partReasoning, text: "again"}, {kind: partText, text: "三"},
	}
	if !slices.Equal(got.Parts, want) || got.plainText() != "一二三" {
		t.Fatalf("unexpected answer after retry: %+v", got)
	}
}

func TestHistoryExcerpt(t *testing.T) {
	for _, text := range []string{"", "  ", "\n abc\t\u3000中文   🙂 ", "foo bar\n", strings.Repeat("你好", 100)} {
		for _, limit := range []int{3, 4, 40, 120} {
			want := strings.Join(strings.Fields(text), " ")
			if runes := []rune(want); len(runes) > limit {
				want = string(runes[:limit]) + "…"
			}
			if got := historyExcerpt(text, limit); got != want {
				t.Errorf("historyExcerpt(%q, %d) = %q, want %q", text, limit, got, want)
			}
		}
	}
}

func BenchmarkStreamDeltas(b *testing.B) {
	var m Mod
	for b.Loop() {
		chat := &conversation{Messages: []message{{Role: "assistant"}}}
		for range 1024 {
			m.applyDelta(workerResult{chat: chat, reasoning: "思考 "})
		}
		for range 2048 {
			m.applyDelta(workerResult{chat: chat, text: "answer "})
		}
	}
}

func BenchmarkHistoryPreview(b *testing.B) {
	text := strings.Repeat("很长的回复 with Markdown **text**\n", 1024)
	chat := &conversation{Messages: []message{
		{Role: "assistant", Parts: []messagePart{{kind: partText, text: text}}},
	}}
	for b.Loop() {
		chat.historyPreview("")
	}
}

func BenchmarkSaveChat(b *testing.B) {
	s := &store{path: filepath.Join(b.TempDir(), "settings.json")}
	chat := &conversation{id: "benchmark"}
	for range 100 {
		chat.Messages = append(chat.Messages,
			message{Role: "user", Text: "Hello"},
			message{Role: "assistant", Parts: []messagePart{
				{kind: partReasoning, text: "Thinking"},
				{kind: partText, text: "Answer"},
			}},
		)
	}
	for b.Loop() {
		if err := s.saveChat(chat); err != nil {
			b.Fatal(err)
		}
	}
}
