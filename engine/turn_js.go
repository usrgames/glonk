package engine

import (
	"syscall/js"
	"time"
)

// pageTurn gives the page a turn after a frame of the tick at began that left no time before the next
// one, and returns a channel that is closed once it has had it. It returns nil where time is left.
//
// Go in a page hands the browser a turn only while every goroutine waits. After a frame that ran past its
// share the next tick is there already, so without this Run would not wait, and the page would not paint
// or hear a key again. A millisecond left counts as none, so that a tick cannot come due unnoticed.
//
// The wait is for a message and not for a timer, because a browser holds a timer set from a timer back
// for 4 ms, which a game near its share would pay in frames. The message goes there and back: Chrome runs
// one sent once before the page's own timers that came due during the frame.
func pageTurn(began time.Time, period time.Duration) <-chan struct{} {
	if period-time.Since(began) > time.Millisecond {
		return nil
	}
	had := make(chan struct{})
	ports := js.Global().Get("MessageChannel").New()
	back := false
	var heard js.Func
	heard = js.FuncOf(func(port js.Value, _ []js.Value) any {
		if !back {
			back = true
			port.Call("postMessage", nil)
			return nil
		}
		ports.Get("port1").Call("close") // naming ports here keeps the two from being collected before
		heard.Release()
		close(had)
		return nil
	})
	ports.Get("port1").Set("onmessage", heard)
	ports.Get("port2").Set("onmessage", heard)
	ports.Get("port1").Call("postMessage", nil)
	return had
}
