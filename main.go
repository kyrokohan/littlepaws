// Command littlepaws runs your shell with a little cat in your terminal.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"

	"golang.org/x/term"

	"github.com/kyrokohan/littlepaws/internal/relay"
)

// envPID names the running littlepaws in its shell's environment, so a second one refuses.
const envPID = "LITTLEPAWS_PID"

func main() { os.Exit(run()) }

// run starts the user's shell through the relay and returns the exit status to leave with.
func run() int {
	if os.Getenv(envPID) != "" {
		fmt.Fprintln(os.Stderr, "littlepaws: already running in this terminal")
		return 1
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "littlepaws: needs a terminal")
		return 1
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), envPID+"="+strconv.Itoa(os.Getpid()))
	status, err := relay.Run(os.Stdin, os.Stdout, cmd)
	if err != nil {
		fmt.Fprintln(os.Stderr, "littlepaws:", err)
		return 1
	}
	return status
}
