# third_party

## mygo

`third_party/mygo` is [MyGo](https://github.com/egoist/mygo) at tag
`v1.0.0-beta.15` (commit `646d637b8`), the version `go.mod` requires, with one
change. `go.mod` replaces `github.com/egoist/mygo` with this folder, so a
build needs no other source of MyGo.

The folders the build never reads are left out: `docs`, `docs-zh`,
`benchmarks`, `examples`, `website` and `.github`. Every other file is the
tag's, byte for byte, but the one below.

### The change: text input on iOS

File: `mygo/internal/mobile/ios/Sources/MyGoHost/SurfaceWindow.swift`.

On iOS the keyboard edits the text through `UITextInput` / `UIKeyInput`
(`insertText`, `deleteBackward`, `setMarkedText`, `unmarkText`,
`replace(_:withText:)`, the selection). Each of these calls sends the edit to
Go and waits for the answer on the main thread (`edit` → `Go.answer` →
`mygo_event` → `transport.wait` in `internal/mobile/transport.go`). While it
waits, the main thread runs the calls Go makes in the meantime, and Go makes
one with every key typed: `clientEditor.changed` (`ui/textclient.go`) →
`updateTextInput` → `surface.SetTextInput` → `syncText`
(`internal/mobile/textinput.go`) sends `SetTextInput`.

So `SurfaceWindow.setTextInput` ran *inside* UIKit's own `insertText`, before
the edit's answer was applied: it told the keyboard of a change of text and
selection (`inputDelegate.textWillChange` / `selectionWillChange` /
`selectionDidChange` / `textDidChange`) in the middle of the keyboard's own
edit, and could change the first responder or reload the input views
(`becomeFirstResponder`, `resignFirstResponder`, `reloadInputViews`) under
it. The edit menu's calls (`showMenu`, `hideMenu`) ran there likewise.

The change keeps these calls out of the keyboard's calls:

- `fromKeyboard` counts the keyboard's calls that wait for Go (`edit`,
  `text(in:)`, `rect`, `selectionRects(for:)`, `closestPosition(to:)`).
- While one is running, `setTextInput`, `showMenu` and `hideMenu` are held
  (`afterKeyboard`) and run in order on the main queue once the keyboard's
  call has returned (`runHeldCalls`).
- A `SetTextInput` held across an edit is older than that edit's answer: it
  keeps the answer's document and caret and tells the keyboard of no change,
  since the edit was the keyboard's own (`applyTextInput(_:stale:)`). Its
  traits, its serial and whether the keyboard shows still apply.

Nothing changes off iOS, nor in Go.

### The `mygo` command

The iOS host is Swift source the `mygo` command embeds
(`mygo/internal/mobile/ios/embed.go`) and compiles into the app, so the
`replace` alone does not bring the change to an iOS build: the command must be
built from this folder too, and `mygo-cli` told to run it.

```sh
(cd third_party/mygo && go build -o /tmp/mygo-patched/mygo ./cmd/mygo)
MYGO_CLI_BINARY=/tmp/mygo-patched/mygo bash .github/scripts/build.sh ios/arm64
```

`.github/workflows/build-ios-ipa.yml` does both.

### The second change: where a hang is

Files: `mygo/internal/mobile/hang.go`, with calls of it in `transport.go` and
`backend.go`.

The first change did not end the freeze: the iPhone's reports of it (the
system ends the app for a "scene-update watchdog transgression") show the
main thread asleep in Go, in `transport.wait`, and every other thread of Go
asleep too, with no processor time used. Go's main thread and the UI thread
wait for each other, somewhere those reports cannot show, as they hold no
goroutine.

So when the UI thread has waited two seconds for Go's answer to an event,
it writes the stack of every goroutine, and the last events and calls
between the two threads, to `mygo-hang-<pid>-<n>.txt` in the app's `tmp` and
`Documents` folders. The wait itself goes on as before. This is there to
find the cause, and goes once it is found.

### The third change: the UI thread and Go's main thread no longer wait for each other

Files: `mygo/internal/mobile/transport.go`, `backend.go` and `textinput.go`,
with `unheld_test.go`.

MyGo's two threads take turns: the UI thread runs the calls Go makes while
it waits for Go's answer to an event, and Go's main thread answers the
events. One case was left out. A call Go's main thread *waits for* (as
`SetStack`, which moves the screens of the system's stack, or `Screen`) is
run by the UI thread, and UIKit may ask the text input something from
within it: where the caret is, what the text around it is, or a key the
user typed meanwhile. That question is an event the UI thread waits for the
answer of, and the main thread, which alone answers, waits for the call to
return. Neither goes on: the app freezes, and the system ends it.

`deliver` now sees that the UI thread asks from within such a call
(`transport.held`), and does not make it wait. A question has no answer,
and the host goes by its own copy of the text and of the caret, as it does
when Go is not running. What the user did (text typed, a key, the app
going to the background) is kept and handled as soon as the main thread is
free, and the host is told the state after it (`SetTextInput`), as of any
change the content makes.

`TestEventWithinCallMainWaitsFor` is that case: without the change it never
ends. The first three times the case happens in an app, it is written to
`mygo-unheld-<pid>-<n>.txt`, next to the reports of hangs, with the call
and the event it was.
