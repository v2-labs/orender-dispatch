package procexec

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// LookPath finds an executable regular file called file in the directories of pathEnv, a
// PATH-style list. It never reads this process's PATH. A symlink is followed to check the file
// but the path returned is the one found, not the target. A file with a slash in its name is
// checked as written. An absent name, a directory and a file that is not executable give an
// error that wraps ErrNotFound. An empty element of pathEnv is skipped.
func LookPath(file, pathEnv string) (string, error) {
	if file == "" {
		return "", fmt.Errorf("%w: the name is empty", ErrNotFound)
	}
	if strings.Contains(file, "/") {
		if isExecutable(file) {
			return file, nil
		}
		return "", fmt.Errorf("%w: %s is not an executable file", ErrNotFound, file)
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		if candidate := filepath.Join(dir, file); isExecutable(candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%w: %s is on none of the PATH directories", ErrNotFound, file)
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// TerminationSignals returns the signals that ask a process to stop: SIGTERM and SIGINT. It is
// the one place a signal is named outside this package, so that the launcher and the command
// line import neither syscall nor os/exec.
func TerminationSignals() []os.Signal {
	return []os.Signal{syscall.SIGTERM, syscall.SIGINT}
}

// BrokenPipeSignals returns SIGPIPE. A program that asks to be notified of it is not ended by it
// when a write to a closed standard output fails: the write returns an error instead, which is
// how a broken progress stream is told from a run that goes on.
func BrokenPipeSignals() []os.Signal {
	return []os.Signal{syscall.SIGPIPE}
}
