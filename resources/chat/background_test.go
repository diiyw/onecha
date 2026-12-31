package chat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/onix-engine/onix/module"

	"github.com/diiyw/oneach/resources/chat/host"
)

func checkReplyService(t *testing.T, want bool) {
	t.Helper()
	const replyWorking = 2 // OneachNative.REPLY_WORKING
	if got := host.FrameFlags()&replyWorking != 0; got != want {
		t.Fatalf("Android reply service requested = %v, want %v", got, want)
	}
}

func waitForIdle(t *testing.T, completed <-chan string, want ...string) {
	t.Helper()
	if completed == nil {
		t.Fatal("active reply did not get background time")
	}
	var got []string
	timeout := time.After(5 * time.Second)
	for {
		select {
		case id, ok := <-completed:
			if !ok {
				if !slices.Equal(got, want) {
					t.Fatalf("notified %v, want %v", got, want)
				}
				return
			}
			got = append(got, id)
		case <-timeout:
			t.Fatal("reply blocked without UI frames")
		}
	}
}

func TestBackgroundStreamSavesWithoutFrames(t *testing.T) {
	m, transcript := newStreamingChat(t)
	chat := m.active
	chat.cancel, chat.Messages, chat.draft = nil, nil, "test"
	m.renderTranscript()
	m.settings.Channels = []providerChannel{{
		ID: "test", Enabled: true,
		ProviderConfig: ProviderConfig{Protocol: protocolOpenAI, Model: "local", BaseURL: "https://model.test"},
	}}
	m.secrets["test"] = "local"
	start := make(chan struct{})
	const chunk = "data: {\"choices\":[{\"delta\":{\"content\":\"word \"}}]}\n\n"
	const count = 320
	m.llm.http.Transport = retryTransport(func(r *http.Request) (*http.Response, error) {
		select {
		case <-start:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader(strings.Repeat(chunk, count) + "data: [DONE]\n\n"))}, nil
	})
	var wakes atomic.Int32
	m.wake = func() { wakes.Add(1) }
	checkReplyService(t, false)
	m.send()
	checkReplyService(t, true)
	before, _ := transcript.Serialize()
	idle := m.enterBackground()
	close(start)
	var uiJob bool
	m.submit(workerResult{kind: "file", fileDone: func() { uiJob = true }})
	waitForIdle(t, idle, chat.id)
	checkReplyService(t, false)
	if err := m.Update(nil, module.Tick{}); err != nil {
		t.Fatal(err)
	}
	after, _ := transcript.Serialize()
	if before != after || uiJob || wakes.Load() != 0 {
		t.Fatal("background stream changed the UI or requested frames")
	}
	saved, err := m.store.loadChat(chat.id, m.store.chatPath(chat.id))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Messages) != 2 || saved.Messages[1].plainText() != strings.Repeat("word ", count) {
		t.Fatal("incomplete background history")
	}
	m.stopBackground()
	m.drainResults()
	after, _ = transcript.Serialize()
	if !uiJob || !strings.Contains(after, "word word") || chat.cancel != nil || m.answerView != nil {
		t.Fatal("resume did not present the completed turn and deferred UI work")
	}
	if m.enterBackground() != nil {
		t.Fatal("idle chat requested background execution")
	}
}

// Android can stop scheduling Choreographer callbacks before delivering
// onPause. No UI frame or native reader is available during this transfer.
func TestReplyContinuesAcrossFrameGap(t *testing.T) {
	m, transcript := newStreamingChat(t)
	chat := m.active
	chat.id = "background"
	m.chats = []*conversation{chat}
	m.replyEvents = newReplyEvents()
	before, _ := transcript.Serialize()
	half, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := range 320 {
			if i == 160 {
				close(half)
				select {
				case <-resume:
				case <-m.closed:
					return
				}
			}
			m.submit(workerResult{chat: chat, kind: "delta", text: "abc "})
		}
		m.submit(workerResult{chat: chat, kind: "done"})
	}()
	select {
	case <-half:
	case <-time.After(5 * time.Second):
		t.Fatal("stream stalled between the last frame and onPause")
	}
	m.enterBackground()
	close(resume)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream stalled without a notification listener")
	}
	checkReplyService(t, false)
	saved, err := m.store.loadChat(chat.id, m.store.chatPath(chat.id))
	if err != nil || saved.Messages[0].plainText() != strings.Repeat("abc ", 320) {
		t.Fatalf("background history was not complete before resume: %v", err)
	}
	after, _ := transcript.Serialize()
	if after != before {
		t.Fatal("worker touched the paused renderer")
	}
	m.stopBackground()
	// A delayed Android listener must still receive each saved ID exactly once.
	m.submit(workerResult{chat: chat, kind: "done"})
	if m.replyEvents.next() != chat.id || m.replyEvents.next() != "" {
		t.Fatal("lost or duplicated a completion across resume")
	}
	m.drainResults()
	after, _ = transcript.Serialize()
	if !strings.Contains(after, "abc abc") {
		t.Fatal("resume did not show the saved answer")
	}
}

func TestBackgroundApprovalAndRetry(t *testing.T) {
	m, transcript := newStreamingChat(t)
	chat := m.active
	chat.id = "first"
	other := &conversation{id: "other", Messages: []message{{Role: "assistant"}}, cancel: func() {}}
	m.chats = []*conversation{chat, other}
	m.submit(workerResult{chat: chat, kind: "delta", text: "discard"})
	m.drainResults()
	idle := m.enterBackground()
	m.submit(workerResult{chat: chat, kind: "retry-start"})
	m.submit(workerResult{chat: chat, kind: "delta", text: "replacement"})
	m.submit(workerResult{chat: chat, kind: "tool-start", activity: toolActivity{Status: toolRunning}})
	a := &toolApproval{ctx: t.Context(), reply: make(chan bool, 1), detail: "needs approval"}
	m.submit(workerResult{chat: chat, kind: "approval", approval: a})
	m.submit(workerResult{chat: other, kind: "delta", text: "another chat"})
	m.submit(workerResult{chat: other, kind: "done"})
	waitForIdle(t, idle, other.id)
	checkReplyService(t, false)
	m.stopBackground()
	if chat.approval != a || len(a.reply) != 0 || other.cancel != nil {
		t.Fatal("approval was bypassed or idle was signalled while another chat was running")
	}
	m.drainResults()
	markup, _ := transcript.Serialize()
	if strings.Contains(markup, "discard") || !strings.Contains(markup, "replacement") {
		t.Fatal("retry did not replace the old response")
	}
	if m.enterBackground() != nil {
		t.Fatal("waiting for approval should not keep the app awake")
	}
	m.stopBackground()
	m.resolveToolApproval(chat, true)
	checkReplyService(t, true)
	if !<-a.reply {
		t.Fatal("approval lost on resume")
	}
}

func TestReplyServiceTracksAllForegroundTurns(t *testing.T) {
	m, _ := newStreamingChat(t)
	chat := m.active
	chat.id = "active"
	other := &conversation{id: "other", Messages: []message{{Role: "assistant"}}, cancel: func() {}}
	m.chats = []*conversation{chat, other}
	r := &retryConfirmation{ctx: t.Context(), err: errors.New("temporary failure"), reply: make(chan bool, 1)}
	m.applyResult(workerResult{kind: "retry-confirmation", chat: chat, retry: r})
	checkReplyService(t, true) // The other conversation still needs the service.
	m.deleteChat(other.id)
	checkReplyService(t, false)
	m.resolveRetry(chat, true)
	checkReplyService(t, true)
	m.applyResult(workerResult{kind: "tool-start", chat: chat, activity: toolActivity{Status: toolRunning}})
	a := &toolApproval{ctx: t.Context(), reply: make(chan bool, 1)}
	m.applyResult(workerResult{kind: "approval", chat: chat, approval: a})
	checkReplyService(t, false)
	m.applyResult(workerResult{kind: "tool-done", chat: chat, toolStatus: toolFailed})
	checkReplyService(t, true)
	m.applyResult(workerResult{kind: "done", chat: chat, stopped: true})
	checkReplyService(t, false)
}

func TestBackgroundAllowAllAndStaleReplies(t *testing.T) {
	m, _ := newStreamingChat(t)
	chat := m.active
	chat.id, chat.completionID = "test", 2
	m.chats = []*conversation{chat}
	m.settings.AllowAllTools = true
	idle := m.enterBackground()
	m.submit(workerResult{chat: chat, kind: "done", completionID: 1})
	m.submit(workerResult{chat: &conversation{deleted: true}, kind: "done"})
	a := &toolApproval{ctx: context.Background(), reply: make(chan bool, 1)}
	m.submit(workerResult{chat: chat, completionID: 2, kind: "approval", approval: a})
	select {
	case allowed := <-a.reply:
		if !allowed {
			t.Fatal("saved allow-all setting was ignored")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("automatic approval required a frame")
	}
	select {
	case <-idle:
		t.Fatal("released background execution while still working")
	default:
	}
	m.stopBackground()
	waitForIdle(t, idle)
	m.submit(workerResult{chat: chat, completionID: 2, kind: "delta", text: "resumed"})
	m.submit(workerResult{chat: chat, completionID: 2, kind: "done"})
	m.drainResults()
	if chat.Messages[0].plainText() != "resumed" {
		t.Fatal("incorrect response after returning mid-stream")
	}
}

func TestBackgroundImageAndRapidResume(t *testing.T) {
	m, transcript := newStreamingChat(t)
	chat := m.active
	chat.id = "image"
	chat.Messages[0] = message{Role: "assistant", ImageMode: true}
	m.chats = []*conversation{chat}
	m.renderTranscript()
	for range 10 {
		idle := m.enterBackground()
		if m.enterBackground() != nil {
			t.Fatal("duplicate lifecycle callback acquired a second grant")
		}
		m.stopBackground()
		waitForIdle(t, idle)
		checkReplyService(t, true)
	}
	data := testImage(t)
	file := generatedImage{
		attachment: attachment{Image: true, Name: "test.png", ThumbURL: thumbPrefix + "test", Data: data},
		preview:    decodeThumbnail(data, true),
	}
	idle := m.enterBackground()
	m.submit(workerResult{chat: chat, kind: "done", generated: []generatedImage{file}, text: "caption"})
	waitForIdle(t, idle, chat.id)
	if len(m.images.previews) != 0 {
		t.Fatal("image uploaded while the surface was suspended")
	}
	saved, err := m.store.loadChat(chat.id, m.store.chatPath(chat.id))
	if err != nil || len(saved.Messages[0].Files) != 1 || saved.Messages[0].plainText() != "caption" {
		t.Fatalf("image was not saved in the background: %v", err)
	}
	m.stopBackground()
	m.drainResults()
	m.drainResults()
	markup, _ := transcript.Serialize()
	if len(m.images.previews) != 1 || strings.Count(markup, "generated-save-test") != 1 || strings.Contains(markup, "generating-label") {
		t.Fatal("expected a single image preview and no progress indicator on resume")
	}
}

func TestBackgroundNotificationsArePerSavedReply(t *testing.T) {
	m, _ := newStreamingChat(t)
	for _, id := range []string{"first", "stopped", "failed", "last"} {
		m.chats = append(m.chats, &conversation{id: id, cancel: func() {},
			Messages: []message{{Role: "assistant", Text: id}}})
	}
	completed := m.enterBackground()
	m.submit(workerResult{chat: m.chats[0], kind: "done"})
	select {
	case id := <-completed:
		if id != "first" {
			t.Fatalf("got %q", id)
		}
		if _, err := m.store.loadChat(id, m.store.chatPath(id)); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("notification waited for the other sessions")
	}
	m.submit(workerResult{chat: m.chats[0], kind: "done"})
	m.submit(workerResult{chat: m.chats[1], kind: "done", stopped: true})
	m.submit(workerResult{chat: m.chats[2], kind: "done", err: errors.New("request failed")})
	m.submit(workerResult{chat: m.chats[3], kind: "done"})
	waitForIdle(t, completed, "last")
}

func TestOpenReplyAfterColdAndWarmStart(t *testing.T) {
	m, transcript := newStreamingChat(t)
	t.Cleanup(func() { requestedReply = "" })
	chat := &conversation{id: "cold-start", Messages: []message{{Role: "assistant", Text: "saved reply"}}}
	if err := m.store.saveChat(chat); err != nil {
		t.Fatal(err)
	}
	requestedReply = chat.id
	m.loadingDir = true
	m.openRequestedReply()
	if requestedReply == "" || len(m.chats) != 0 {
		t.Fatal("tap consumed before history directory was ready")
	}
	m.loadingDir = false
	m.openRequestedReply()
	markup, _ := transcript.Serialize()
	if requestedReply != "" || m.active.id != chat.id || !strings.Contains(markup, "saved reply") || !m.scrollTranscript {
		t.Fatal("cold start missed the requested reply")
	}
	first := m.active
	first.draft = "keep draft"
	m.showChat(m.blank)
	m.setPanel(true)
	requestedReply = chat.id
	m.openRequestedReply()
	if m.active != first || len(m.chats) != 1 || first.draft != "keep draft" || m.drawerPage != drawerClosed {
		t.Fatal("warm start must reuse the existing conversation and close overlays")
	}
	m.deleteChat(chat.id)
	for _, id := range []string{chat.id, "../outside", "a/b", "..", "bad\x00id"} {
		requestedReply = id
		m.openRequestedReply()
		if m.active != m.blank || len(m.chats) != 0 {
			t.Fatalf("unexpected navigation for %q", id)
		}
	}
}
