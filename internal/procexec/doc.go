// Package procexec starts a command in its own process group, signals the group, waits for it and
// classifies how it ended. It is the only production package that imports os/exec and syscall;
// the one test-support exception is internal/teststub.
package procexec
