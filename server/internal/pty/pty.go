package pty

import (
	"io"
)

// SessionIDEnv is the environment variable that names the Orbit terminal (session ID) a process
// runs in. The pty-host worker sets it for its child, so the shell and everything started in it,
// agent CLI hooks included, inherit it.
const SessionIDEnv = "ORBIT_SESSION_ID"

type PTY interface {
	io.Reader
	io.Writer
	io.Closer
	Resize(cols, rows uint16) error
	ProcessID() int
	Wait() (int, error)
}
