package chat

import "github.com/diiyw/oneach/resources/chat/host"

// Mobile lifecycle callbacks and Onix frames are serialized on the native
// main thread. Workers only read the atomic background pointer in submit.
var mobileChat *Mod

type backgroundRun struct {
	stop      chan struct{}
	stopped   chan struct{}
	completed chan string
}

// enterBackground hands the conversation state to a single consumer. The
// native waiter receives each saved reply ID immediately. Closing the channel
// releases the OS grant when all turns are finished or waiting for the user.
func (m *Mod) enterBackground() <-chan string {
	if m.background.Load() != nil {
		return nil
	}
	m.cancelSelectionPress()
	m.workspace.cancelPress()
	run := &backgroundRun{stop: make(chan struct{}), stopped: make(chan struct{})}
	m.background.Store(run)
	pending, working := m.syncReplyStatus()
	if pending == 0 {
		close(run.stopped)
		return nil
	}
	if working {
		// No new turns can start while paused. Even if the OS refuses the
		// service, every pending turn has room to finish without a reader.
		run.completed = make(chan string, pending)
	}
	go m.consumeReplies(run)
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

func (m *Mod) consumeReplies(run *backgroundRun) {
	defer close(run.stopped)
	completed := run.completed
	defer func() {
		if completed != nil {
			close(completed)
		}
	}()
	for {
		select {
		case <-run.stop:
			return
		case result := <-m.replies:
			if m.applyReply(result) && completed != nil {
				completed <- result.chat.id
			}
			if result.changesReplyStatus() {
				pending, working := m.syncReplyStatus()
				if !working && completed != nil {
					close(completed)
					completed = nil
				}
				if pending == 0 {
					return
				}
			}
		}
	}
}

// Join before the next frame or input event can inspect conversation state.
func (m *Mod) stopBackground() {
	if run := m.background.Load(); run != nil {
		close(run.stop)
		<-run.stopped
		m.background.Store(nil)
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
