# third_party

## mygo

`third_party/mygo` is [MyGo](https://github.com/egoist/mygo) at tag
`v1.0.0-beta.15` (commit `646d637b8`), the version `go.mod` requires, with the
two changes below. `go.mod` replaces `github.com/egoist/mygo` with this
folder, so a build needs no other source of MyGo.

The folders the build never reads are left out: `docs`, `docs-zh`,
`benchmarks`, `examples`, `website` and `.github`. Every other file is the
tag's, byte for byte, but those the two changes name.

### The fix: the UI thread and Go's main thread no longer wait for each other

Files: `mygo/internal/mobile/transport.go`, `backend.go` and `textinput.go`,
with the test `unheld_test.go`.

On an iPhone, MixMusic froze in a text field, and the system ended it ten
seconds later ("scene-update watchdog transgression", `0x8BADF00D`). Its
reports show the main thread asleep in Go, every other thread of Go asleep
too, and no processor time used: two threads waiting for each other.

MyGo's two threads take turns. The UI thread runs the calls Go makes while
it waits for Go's answer to an event (`transport.wait`), and Go's main
thread answers the events (`Backend.handleAll`). One case was left out: a
call Go's main thread itself *waits for*. The UI thread runs it, and if
UIKit asks the text input something from within it, that question is an
event the UI thread waits for the answer of, while the main thread, which
alone answers, waits for the call to return.

What the app wrote on the iPhone (iOS 26.6) when it met the case:

- Go's main thread: `Backend.handleAll` → `textEvent` (`EventTextReplace`,
  Return in the search field) → `surface.replace` → `surface.key` →
  `engine.key` → the router's effect (`ui/router_stack.go`,
  `routerStack.sync`) → `surface.SetStack` → `transport.send`, waiting for
  the reply.
- The UI thread: `deliver` → `transport.wait` → `transport.drain` →
  `cHost.call` (`SetStack`: `Navigation.setStack` moves the surface's view
  to the new screen, `Navigation.swift`) → UIKit → `unmarkText` →
  `SurfaceWindow.edit` → `Go.answer` → `mygo_event` → `deliver`
  (`EventTextUnmark`), which used to wait there for good.

`SetStack` is what a phone's layout sends as its router moves
(`Router.SystemStack`, which `phoneshell.go` sets), so whatever a text field
did that moved the router froze the app.

`deliver` now sees that the UI thread asks from within a call the main
thread waits for (`transport.held`, counted in `transport.drain` for the
requests `transport.send` marks `main`), and does not make it wait. A
question has no answer, and the host goes by its own copy of the text and
of the caret, as it does when Go is not running. What the user did (text
typed, a key, the app going to the background: `lateEvent`) is kept and
handled as soon as the main thread is free, and the host is told the state
after it (`SetTextInput`), as of any change the content makes.

Every case this changes used to end in that freeze: nothing else behaves
differently. `TestEventWithinCallMainWaitsFor` is the case, and never ends
without the change.

### The other change: text input on iOS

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

This was the first change made, before the iPhone's reports told where the
freeze was, and it did not end it: the fix above did. The build that works
on the iPhone has both, and no build without this one was tried there, so
it is kept, though nothing shows it is needed.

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
