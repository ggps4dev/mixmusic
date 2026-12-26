package mobile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A wait Go does not answer writes where every goroutine is, and goes on
// waiting: it returns the answer when it comes.
func TestHangReport(t *testing.T) {
	dir := t.TempDir()
	after, dirs := hangAfter, hangDirs
	hangAfter, hangDirs = 5*time.Millisecond, []string{dir}
	defer func() { hangAfter, hangDirs = after, dirs }()

	tr := newTransport(&loopHost{onCall: func(byte) {}})
	noteHang("event", []byte{42}, true)
	done := make(chan []byte, 1)
	go func() {
		// Go answers once the second report is there.
		for {
			if got, _ := filepath.Glob(filepath.Join(dir, "mygo-hang-*-2.txt")); len(got) == 1 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		done <- []byte("late")
	}()
	if got := string(tr.wait(done)); got != "late" {
		t.Fatalf("wait returned %q, not the answer", got)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "mygo-hang-*.txt"))
	if len(files) != 2 {
		t.Fatalf("%d reports, not 2: %v", len(files), files)
	}
	text, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"the UI thread has waited", "event      42 true", "Every goroutine:", "goroutine ", "TestHangReport"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the report lacks %q:\n%s", want, text)
		}
	}
}
