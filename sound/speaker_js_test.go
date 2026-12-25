package sound

import (
	"syscall/js"
	"testing"
	"time"
)

// In a browser the speaker fills every frame the device asks for, turn after turn: what it leaves is a
// gap. Node has no sound device, so one that keeps what it is handed stands in for the page's.
func TestEveryFrameIsPlayedInABrowser(t *testing.T) {
	var process js.Value // oto's own, which the page calls for each turn
	nothing := js.FuncOf(func(js.Value, []js.Value) any { return nil })
	listen := js.FuncOf(func(_ js.Value, args []js.Value) any { process = args[1]; return nil })
	asked := 0
	create := js.FuncOf(func(_ js.Value, args []js.Value) any {
		asked = args[0].Int()
		return map[string]any{"addEventListener": listen, "connect": nothing}
	})
	js.Global().Set("AudioContext", js.FuncOf(func(js.Value, []js.Value) any {
		return map[string]any{"createScriptProcessor": create, "suspend": nothing}
	}))
	js.Global().Set("document", map[string]any{"addEventListener": nothing})

	m := NewMixer(0)
	m.PlayHere(steady(0.5, 10*Rate), 1)
	s, err := Open(m)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for turn := range 20 {
		time.Sleep(5 * time.Millisecond) // for oto to read ahead
		got, silent := 0, 0
		take := js.FuncOf(func(_ js.Value, args []js.Value) any {
			for i := range args[0].Length() {
				if got++; args[0].Index(i).Float() == 0 {
					silent++
				}
			}
			return nil
		})
		process.Invoke(map[string]any{"outputBuffer": map[string]any{"copyToChannel": take}})
		take.Release()
		if got != 2*asked || silent > 0 {
			t.Fatalf("turn %d: wanted all of 2 ears of %d frames played, got %d of %d silent", turn, asked, silent, got)
		}
	}
}
