// Package safego launches background goroutines with panic isolation.
//
// A panic in any goroutine otherwise unwinds to the top of the process and
// kills the whole application. Every background goroutine started by this
// codebase goes through Go so a single faulty callback or handler degrades
// into a log line instead of a crash.
package safego

import (
	"log/slog"
	"runtime/debug"
)

// Go runs fn in a new goroutine. If fn panics, the panic is recovered and
// logged with its stack trace under the supplied name.
//
// fn still owns its own deferred cleanup (WaitGroup.Done, resource closes):
// those defers run before the panic reaches the recover here.
func Go(name string, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("goroutine panicked", "name", name, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		fn()
	}()
}
