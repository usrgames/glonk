package engine

import (
	"fmt"
	"os"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// procReadConsoleInput is not in x/sys.
var procReadConsoleInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")

// readInput streams what is typed on f in chunks until f fails, then closes the channel.
// stop ends the stream and returns only once the reader has stopped, so nothing reads f
// after it returns: the next reader of f gets everything typed from then on. A chunk read
// but not yet received when stop is called is dropped.
//
// The reader waits for input and for stop at once, and reads only when there is input. It
// reads the console's records, since a Read of a console cannot be stopped and takes Ctrl-Z
// for the end of the input. An f that is no console, a pipe, has no records: see readBlocking.
func readInput(f *os.File) (<-chan []byte, func()) {
	console := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(console, &mode) != nil {
		return readBlocking(f)
	}
	wake, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return readBlocking(f)
	}

	ch := make(chan []byte)
	done := make(chan struct{})
	exited := make(chan struct{})

	go func() {
		defer close(exited)
		defer close(ch)
		records := make([]consoleRecord, 1024)
		var text consoleText
		for {
			// When both are ready the answer is the first, so stop comes before what was typed.
			ready, err := windows.WaitForMultipleObjects([]windows.Handle{wake, console}, false, windows.INFINITE)
			if err != nil || ready != windows.WAIT_OBJECT_0+1 {
				return
			}
			var n uint32
			ok, _, _ := procReadConsoleInput.Call(uintptr(console), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&n)))
			if ok == 0 {
				return
			}
			b := text.read(records[:n])
			if len(b) == 0 {
				continue
			}
			select {
			case ch <- b:
			case <-done:
				return
			}
		}
	}()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			close(done)
			windows.SetEvent(wake)
			<-exited
			windows.CloseHandle(wake)
		})
	}
}

// enableEscapes makes the console fd is read the escape sequences written to it, which it may
// otherwise print. restore puts it back as it was.
func enableEscapes(fd int) (restore func() error, err error) {
	console := windows.Handle(fd)
	var mode uint32
	if err := windows.GetConsoleMode(console, &mode); err != nil {
		return nil, err
	}
	if err := windows.SetConsoleMode(console, mode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		return nil, fmt.Errorf("this console does not take escape sequences, run the program in Windows Terminal: %w", err)
	}
	return func() error { return windows.SetConsoleMode(console, mode) }, nil
}

// windowPixels is 0 by 0: a console does not say.
func windowPixels(int) (w, h int) { return 0, 0 }

// suspendSupported is false: there is no job control to hand the program to.
const suspendSupported = false

// stopProcess does nothing where there is no SIGTSTP.
func stopProcess() {}
