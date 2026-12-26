package mobile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/internal/mobile/wire"
)

// What follows finds where Go and the UI thread wait for each other
// (third_party/README.md). When the UI thread has waited hangAfter for Go's
// answer to an event, it writes the stack of every goroutine and the last
// events and calls to mygo-hang-<pid>-<n>.txt, in the app's temporary folder
// and in its Documents, twice at most in a wait. Nothing else changes: the
// wait goes on as it did. An event the UI thread sends from within a call
// Go's main thread waits for, which deliver no longer makes wait, is
// reported the same way, to mygo-unheld-<pid>-<n>.txt, the first three times.

// hangAfter is how long the UI thread waits for an answer before the first
// report. An event's handler answers within milliseconds.
var hangAfter = 2 * time.Second

// hangDirs are the folders the reports go to, the app's own when nil.
var hangDirs []string

type hangNote struct {
	at   time.Time
	what string
	op   uint64
	wait bool
}

// hangNotes are the last events and calls, in a ring.
var hangNotes struct {
	sync.Mutex
	ring [256]hangNote
	n    int
}

// noteHang notes an event or a call by its first number, the one package
// wire gives it, and whether its sender waits for an answer.
func noteHang(what string, msg []byte, wait bool) {
	var op uint64
	if len(msg) > 0 {
		op = (&wire.Reader{Buf: msg}).Uvarint()
	}
	hangNotes.Lock()
	hangNotes.ring[hangNotes.n%len(hangNotes.ring)] = hangNote{time.Now(), what, op, wait}
	hangNotes.n++
	hangNotes.Unlock()
}

// reportHang writes the nth report of a wait that began at since.
func reportHang(since time.Time, nth, pending, waiting int) {
	now := time.Now()
	head := fmt.Sprintf("mygo: the UI thread has waited %s for Go's answer to an event (report %d), at %s\n"+
		"calls pending for the UI thread: %d, waits nested: %d\n",
		now.Sub(since).Round(time.Millisecond), nth, now.Format(time.RFC3339Nano), pending, waiting)
	writeReport(fmt.Sprintf("mygo-hang-%d-%d.txt", os.Getpid(), nth), head)
}

// unheld counts the events the UI thread sent from within a call Go's main
// thread waited for (deliver): the first few are reported, to tell which
// call and which event they are.
var unheld atomic.Int32

// reportUnheld writes that the UI thread sent the event msg from within a
// call Go's main thread waits for, and was not made to wait.
func reportUnheld(msg []byte) {
	n := unheld.Add(1)
	if n > 3 {
		return
	}
	var op uint64
	if len(msg) > 0 {
		op = (&wire.Reader{Buf: msg}).Uvarint()
	}
	head := fmt.Sprintf("mygo: the UI thread sent event %d from within a call Go's main thread waits for (report %d), at %s\n"+
		"It was not made to wait: each would have waited for the other.\n",
		op, n, time.Now().Format(time.RFC3339Nano))
	writeReport(fmt.Sprintf("mygo-unheld-%d-%d.txt", os.Getpid(), n), head)
}

// writeReport writes head, the last events and calls and the stack of
// every goroutine to the file name in the folders of reports.
func writeReport(name, head string) {
	var b strings.Builder
	now := time.Now()
	b.WriteString(head)
	b.WriteString("\nThe last events and calls, oldest first (seconds before this report, what, number, waited for):\n")
	hangNotes.Lock()
	first := max(0, hangNotes.n-len(hangNotes.ring))
	for i := first; i < hangNotes.n; i++ {
		n := hangNotes.ring[i%len(hangNotes.ring)]
		fmt.Fprintf(&b, "%10.4f %-8s %4d %v\n", now.Sub(n.at).Seconds(), n.what, n.op, n.wait)
	}
	hangNotes.Unlock()
	b.WriteString("\nEvery goroutine:\n\n")
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	b.Write(buf)
	dirs := hangDirs
	if dirs == nil {
		if runtime.GOOS != "ios" && runtime.GOOS != "android" {
			return
		}
		dirs = []string{os.TempDir()}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dirs = append(dirs, filepath.Join(home, "Documents"))
		}
	}
	for _, dir := range dirs {
		os.WriteFile(filepath.Join(dir, name), []byte(b.String()), 0o644)
	}
}
