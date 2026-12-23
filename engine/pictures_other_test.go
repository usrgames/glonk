//go:build unix && !linux && !darwin

package engine

// runPictures is only asked for where the tests have a pseudo-terminal.
func runPictures() {}
