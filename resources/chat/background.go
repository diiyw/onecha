package chat

import (
	"sync"

	"github.com/diiyw/oneach/resources/chat/host"
)

// Mobile lifecycle callbacks and Onix frames share the native main thread.
var mobileChat *Mod

// Android has one native listener per process. It survives Activity changes
// and can accept a completion before, during or after a lifecycle callback.
// A blank ID asks the listener to recheck the foreground service state.
var androidReplies *replyEvents

type replyEvents struct {
	ready *sync.Cond
	ids   []string
}

func newReplyEvents() *replyEvents {
	return &replyEvents{ready: sync.NewCond(&sync.Mutex{})}
}

func (q *replyEvents) push(id string) {
	q.ready.L.Lock()
	q.ids = append(q.ids, id)
	q.ready.Signal()
	q.ready.L.Unlock()
}

func (q *replyEvents) next() string {
	q.ready.L.Lock()
	defer q.ready.L.Unlock()
	for len(q.ids) == 0 {
		q.ready.Wait()
	}
	id := q.ids[0]
	q.ids[0] = ""
	q.ids = q.ids[1:]
	return id
}

type backgroundRun struct {
	completed chan string
}

// Pausing changes the native execution grant and rendering, never the reader
// of a model stream. Each pending turn can produce at most one completion.
func (m *Mod) enterBackground() <-chan string {
	m.replyMu.Lock()
	defer m.replyMu.Unlock()
	if m.background.Load() != nil {
		return nil
	}
	m.cancelSelectionPress()
	m.workspace.cancelPress()
	run := &backgroundRun{}
	m.background.Store(run)
	if pending, working := m.syncReplyStatus(); working && m.replyEvents == nil {
		run.completed = make(chan string, pending)
	}
	return run.completed
}

// Recompute only on a change of execution state, never per frame or delta.
// A different conversation may still be running while this one waits.
func (m *Mod) syncReplyStatus() (pending int, working bool) {
	for _, chat := range m.chats {
		if chat.cancel == nil {
			continue
		}
		pending++
		if chat.approval == nil && chat.retry == nil {
			working = true
		}
	}
	host.SetReplyWorking(working)
	return pending, working
}

func (r *workerResult) changesReplyStatus() bool {
	switch r.kind {
	case "done", "approval", "retry-confirmation", "tool-done":
		// A timed-out tool can clear a pending approval without a tap.
		return true
	}
	return false
}

// Called by the request goroutine. A full UI queue, a suspended frame loop
// or a delayed lifecycle callback must not stop the next read or tool round.
func (m *Mod) deliverReply(result workerResult) {
	m.replyMu.Lock()
	defer m.replyMu.Unlock()
	select {
	case <-m.closed:
		return
	default:
	}
	saved := m.applyReply(result)
	if !result.changesReplyStatus() {
		return
	}
	_, working := m.syncReplyStatus()
	if m.replyEvents != nil {
		id := ""
		if saved && validReplyID(result.chat.id) {
			id = result.chat.id
		}
		m.replyEvents.push(id)
		return
	}
	if run := m.background.Load(); run != nil && run.completed != nil {
		if saved {
			run.completed <- result.chat.id
		}
		if !working {
			close(run.completed)
			run.completed = nil
		}
	}
}

func (m *Mod) stopBackground() {
	m.replyMu.Lock()
	defer m.replyMu.Unlock()
	m.endBackground()
}

func (m *Mod) endBackground() {
	if run := m.background.Swap(nil); run != nil && run.completed != nil {
		close(run.completed)
	}
}

// The native main thread can receive a notification tap before Onix starts
// or before Android has supplied the app's private files directory.
var requestedReply string

func validReplyID(id string) bool {
	if id == "" || len(id) > 249 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func (m *Mod) openRequestedReply() {
	if requestedReply == "" || m.loadingDir || m.providerDraft.saving || m.workspace != nil && m.workspace.busy {
		return
	}
	id := requestedReply
	requestedReply = ""
	// MainActivity is exported. Only accept a conversation ID, never a path.
	if !validReplyID(id) {
		return
	}
	var target *conversation
	for _, chat := range m.chats {
		if chat.id == id {
			target = chat
			break
		}
	}
	if target == nil && !m.historyLoaded {
		// Cold start: read only the requested file. loadHistory skips known IDs.
		chat, err := m.store.loadChat(id, m.store.chatPath(id))
		if err != nil {
			return
		}
		m.chats = append(m.chats, chat)
		target = chat
	}
	if target == nil || target.deleted {
		return
	}
	if target.project != m.settings.ActiveProject {
		if err := m.switchProject(target.project); err != nil {
			return
		}
	}
	m.setPicker(pickerClosed)
	m.setAttachMenu(false)
	m.openChat(target)
	m.scrollTranscript = true
}
