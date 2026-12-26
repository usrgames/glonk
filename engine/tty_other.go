//go:build !unix && !windows

package engine

import "os"

// readInput streams what is typed on f in chunks until f ends, then closes the
// channel. Without select there is no way to stop a read that is waiting, so
// stop cannot keep the goroutine from taking the next input; see readBlocking.
func readInput(f *os.File) (<-chan []byte, func()) {
	return readBlocking(f)
}

// enableEscapes has nothing to do: only a Windows console has to be asked.
func enableEscapes(int) (restore func() error, err error) {
	return func() error { return nil }, nil
}

// windowPixels is 0 by 0 where there is no such call.
func windowPixels(int) (w, h int) { return 0, 0 }

// suspendSupported is false: there is no job control to hand the program to.
const suspendSupported = false

// stopProcess does nothing where there is no SIGTSTP.
func stopProcess() {}
