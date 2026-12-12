// Package control names the commands that reach the pets' loop from outside: a signal now, a
// hotkey or a socket later.
package control

// Command is one thing the user asks the pets' loop to do.
type Command uint8

const (
	// ToggleHide hides the pets, or shows them again where they were.
	ToggleHide Command = iota + 1
	// Pet pets the cats.
	Pet
)
