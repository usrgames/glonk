//go:build !js

package engine

import "time"

// pageTurn is always nil outside a browser: a terminal shows what it is sent while the program runs on.
func pageTurn(time.Time, time.Duration) <-chan struct{} { return nil }
