package teststub

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// exitNoMain is the exit status of a linked tool that has no main registered. It stops a
// symlink named after a tool from running the whole test suite again.
const exitNoMain = 70

// Dispatch runs the main registered for filepath.Base(os.Args[0]). A test package's TestMain
// calls it first. When the program is a stub, the process ends here, with the main's exit code,
// through syscall.Exit: os.Exit would run the coverage hook of a test binary built with -cover,
// which writes a warning to the standard error of every stub. The return values report what
// Dispatch did, for a caller that wants to exit itself: handled is false when the program is
// not one of the stubs, and the tests then run. A program named after one of the tools but with
// no main registered exits with status 70 instead of running the tests again.
func Dispatch(mains map[string]func(args []string) int) (handled bool, code int) {
	handled, code = dispatch(mains)
	if handled {
		syscall.Exit(code)
	}
	return handled, code
}

func dispatch(mains map[string]func(args []string) int) (handled bool, code int) {
	return dispatchAs(os.Args[0], mains, os.Getenv, os.Setenv)
}

// EnvDepth names the environment variable in which the stubs count how many of them lead to the
// process that reads it.
const EnvDepth = "TESTSTUB_DEPTH"

// exitRecursion is the exit status of a stub chain that is too deep, or of the test binary run by
// a stub.
const exitRecursion = 70

// maxDepth is the longest chain of stubs.
const maxDepth = 8

// dispatchAs is dispatch for a program started as argv0, over an environment it reads and sets.
func dispatchAs(argv0 string, mains map[string]func(args []string) int, getenv func(string) string, setenv func(string, string) error) (handled bool, code int) {
	name := filepath.Base(argv0)
	depth, _ := strconv.Atoi(getenv(EnvDepth))
	_, hasMain := mains[name]
	isStub := hasMain || name == grandchildName
	// The stubs count themselves in EnvDepth, which every process they start inherits: a stub
	// past maxDepth is refused, and so is the test binary itself when a stub started it (a
	// runner that started os.Executable() instead of the symlinked tool would otherwise run the
	// whole suite again, in every process it started).
	switch {
	case isStub && depth >= maxDepth:
		fmt.Fprintf(os.Stderr, "teststub: %q refused: %d stubs deep (limit %d)\n", name, depth, maxDepth)
		return true, exitRecursion
	case !isStub && !isTool(name) && depth > 0:
		fmt.Fprintf(os.Stderr, "teststub: the test binary %q was started by a stub (depth %d) and is refused: start the symlinked tool, not os.Executable()\n", name, depth)
		return true, exitRecursion
	}
	if isStub {
		_ = setenv(EnvDepth, strconv.Itoa(depth+1))
	}
	if name == grandchildName {
		return true, grandchild(os.Args[1:])
	}
	if main, ok := mains[name]; ok {
		return true, main(os.Args[1:])
	}
	for _, tool := range toolNames() {
		if name == tool {
			fmt.Fprintf(os.Stderr, "teststub: no main is registered for %q\n", name)
			return true, exitNoMain
		}
	}
	return false, 0
}

func isTool(name string) bool {
	for _, tool := range toolNames() {
		if name == tool {
			return true
		}
	}
	return false
}

func toolNames() []string {
	return []string{"orender", "oshader", "otexmake", "orender-dispatch"}
}

// LinkTools makes a symlink to the running test binary for each name in dir. The test puts dir
// first on the PATH of the process it starts; the binary then runs the main that Dispatch finds
// for the name it was started as.
func LinkTools(t testing.TB, dir string, names ...string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("teststub: cannot find the test binary: %v", err)
	}
	for _, name := range names {
		if err := os.Symlink(self, filepath.Join(dir, name)); err != nil {
			t.Fatalf("teststub: linking %s: %v", name, err)
		}
	}
}
