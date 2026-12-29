// Package host carries the native host bridge for mobile platforms. The
// Android and iOS hosts poll commands from Go and report results back; Go
// never calls into JNI or Swift, so every call is a plain, mutex-guarded read.
//
// Requests are asynchronous because the Onix module runtime is single
// threaded: the host polls commands from the same thread that would block on
// a synchronous reply, so callers must poll Reply instead of waiting.
package host

import (
	"errors"
	"sync"
	"sync/atomic"
)

// Kind identifies one native request. The numeric values are part of the
// bridge protocol and must match the Android and iOS hosts.
type Kind uint8

const (
	KindPickImage Kind = iota + 1
	KindPickFile
	KindSecretGet
	KindSecretSet
	KindSecretDelete
	KindFilesDir
	KindInstallUpdate
	KindOpenUpdate
	KindCopyText
	KindOpenWorkspace
	KindExportFile
	KindSaveDownload
	KindNotificationPermission
	KindOpenWebURL
)

var ErrUnavailable = errors.New("host: native bridge is unavailable")

var enteredForeground atomic.Bool
var lightTheme atomic.Bool
var replyWorking atomic.Bool
var workspaceBack atomic.Bool
var workspaceHandlesBack atomic.Bool

// SetWorkspaceBackEnabled routes Android Back to a preview or multi-selection.
func SetWorkspaceBackEnabled(enabled bool) { workspaceHandlesBack.Store(enabled) }

// TakeWorkspaceBack consumes a system back action from the Android workspace.
func TakeWorkspaceBack() bool { return workspaceBack.Swap(false) }

// SetLightTheme lets the Android host choose contrasting status bar icons.
func SetLightTheme(light bool) { lightTheme.Store(light) }

// SetReplyWorking tells Android when a user-initiated transfer needs a service.
func SetReplyWorking(working bool) { replyWorking.Store(working) }

// FrameFlags shares one JNI read for UI state, independent of pending commands.
// Keep the bits in sync with OneachNative.java.
func FrameFlags() int {
	var flags int
	if lightTheme.Load() {
		flags |= 1
	}
	if replyWorking.Load() {
		flags |= 2
	}
	if workspaceHandlesBack.Load() {
		flags |= 4
	}
	return flags
}

// HasEnteredForeground reports whether the iOS host has become active.
func HasEnteredForeground() bool { return enteredForeground.Load() }

// Result is one native reply. Text carries short strings, Data carries picked
// file bytes or secret values, and Err carries a host-reported failure.
type Result struct {
	Text string
	Data []byte
	Err  error
}

var state struct {
	sync.Mutex
	sequence uint64
	kind     Kind
	payload  string
	pending  map[uint64]Result
}

// Available reports whether a native host can serve requests.
func Available() bool { return nativeAvailable() }

// Issue queues one native request and returns its sequence number. A zero
// sequence means the platform has no native host.
func Issue(kind Kind, payload string) uint64 {
	if !nativeAvailable() {
		return 0
	}
	state.Lock()
	defer state.Unlock()
	state.sequence++
	state.kind, state.payload = kind, payload
	return state.sequence
}

// Reply returns the completed result for a sequence, if the host has answered.
func Reply(sequence uint64) (Result, bool) {
	state.Lock()
	defer state.Unlock()
	result, ok := state.pending[sequence]
	if ok {
		delete(state.pending, sequence)
	}
	return result, ok
}

func nativeCommand() uint64 {
	state.Lock()
	defer state.Unlock()
	return state.sequence<<8 | uint64(state.kind)
}

func nativeCommandText() string {
	state.Lock()
	defer state.Unlock()
	return state.payload
}

// nativeComplete stores one host reply. status is zero on success.
func nativeComplete(sequence uint64, status int, text string, data []byte) {
	result := Result{Text: text, Data: data}
	if status != 0 {
		result.Err = errors.New(text)
		if text == "" {
			result.Err = errors.New("host: native request failed")
		}
	}
	state.Lock()
	if state.pending == nil {
		state.pending = make(map[uint64]Result)
	}
	state.pending[sequence] = result
	state.Unlock()
}
