package mobile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/internal/mobile/wire"
	"github.com/egoist/mygo/internal/wait"
)

// textStateEvent is the keyboard asking for the state of window 1's input,
// as the host sends it.
func textStateEvent() []byte {
	return encodeEvent(func(w *wire.Writer) {
		w.Uvarint(wire.EventTextState)
		w.Int(1)
	})
}

// textReplaceEvent is the keyboard typing text in window 1's input.
func textReplaceEvent(text string) []byte {
	return encodeEvent(func(w *wire.Writer) {
		w.Uvarint(wire.EventTextReplace)
		w.Int(1)
		w.Bool(false)
		w.Int(0)
		w.Int(0)
		w.String(text)
	})
}

// The UI thread may ask Go something from within a call that Go's main
// thread waits for, as UIKit asks a text input where its caret is while a
// call moves its view. Neither waits for the other: the UI thread has no
// answer, the call returns, and what the user typed meanwhile is handled
// once the main thread is free.
func TestEventWithinCallMainWaitsFor(t *testing.T) {
	b, h := startBackend(t)
	dir := t.TempDir()
	dirs := hangDirs
	hangDirs = []string{dir}
	unheld.Store(0)
	defer func() { hangDirs = dirs }()
	asked := make(chan [2][]byte, 1)
	h.mu.Lock()
	h.answer = func(op uint64, _ *wire.Reader) []byte {
		if op != wire.CallScreen {
			return nil
		}
		// The UI thread, running the call: a question, and what a key types.
		question := deliver(textStateEvent(), true)
		typed := deliver(textReplaceEvent("a"), true)
		asked <- [2][]byte{question, typed}
		return nil
	}
	h.mu.Unlock()

	called := make(chan struct{})
	go func() {
		onMain(b, func() { b.call(&wire.Screen{}, &wire.ScreenReply{}) })
		close(called)
	}()
	wait.For(t, "the call the main thread waits for to return", called)
	got := wait.For(t, "the UI thread to have asked", asked)
	if got[0] != nil || got[1] != nil {
		t.Errorf("the UI thread was answered %v and %v within the call", got[0], got[1])
	}
	if n := b.t.held.Load(); n != 0 {
		t.Errorf("%d calls still held", n)
	}
	// Both are reported, with where the main thread waits.
	reports, _ := filepath.Glob(filepath.Join(dir, "mygo-unheld-*.txt"))
	if len(reports) != 2 {
		t.Fatalf("%d reports, not 2: %v", len(reports), reports)
	}
	if text, _ := os.ReadFile(reports[0]); !strings.Contains(string(text), "transport).send") {
		t.Errorf("the report does not show the call the main thread waits in:\n%s", text)
	}

	// Free again, the main thread answers the UI thread as before.
	var answer []byte
	h.onUI(func() {
		answer = deliver(textStateEvent(), true)
	})
	if answer == nil {
		t.Error("no answer to the UI thread once the call returned")
	}
}

// A call another goroutine waits for leaves the main thread free to answer
// the UI thread, which waits for it as ever.
func TestEventWithinCallOthersWaitFor(t *testing.T) {
	b, h := startBackend(t)
	asked := make(chan []byte, 1)
	h.mu.Lock()
	h.answer = func(op uint64, _ *wire.Reader) []byte {
		if op != wire.CallScreen {
			return nil
		}
		asked <- deliver(textStateEvent(), true)
		return nil
	}
	h.mu.Unlock()

	called := make(chan struct{})
	go func() {
		b.call(&wire.Screen{}, &wire.ScreenReply{})
		close(called)
	}()
	wait.For(t, "the call to return", called)
	if got := wait.For(t, "the UI thread to have asked", asked); got == nil {
		t.Error("the main thread, free, did not answer the UI thread")
	}
}

// What is handled late is what the user did, and what the system does to
// the app: no question, whose answer no one would hear.
func TestLateEvents(t *testing.T) {
	for op, want := range map[uint64]bool{
		wire.EventTextReplace: true, wire.EventTextMark: true, wire.EventTextUnmark: true,
		wire.EventTextDelete: true, wire.EventTextSelect: true, wire.EventTextCommand: true,
		wire.EventKey: true, wire.EventBackground: true, wire.EventTerminating: true,
		wire.EventTextState: false, wire.EventTextRange: false, wire.EventTextBounds: false,
		wire.EventTextIndexAt: false, wire.EventAccessibilityTree: false, wire.EventScrollsAt: false,
	} {
		if !wire.EventWaits(op) {
			t.Errorf("event %d is not one the host waits for", op)
		}
		if got := lateEvent(op); got != want {
			t.Errorf("lateEvent(%d) = %v, want %v", op, got, want)
		}
	}
}
