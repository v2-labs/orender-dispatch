package teststub

import (
	"fmt"
	"os"
	"path/filepath"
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
	name := filepath.Base(os.Args[0])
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

func toolNames() []string {
	return []string{"orender", "oshader", "otexmake", "orender-dispatch"}
}

// LinkTools makes a symlink to the running test binary for each name in dir. The test puts dir
// first on the PATH of the process it starts; the binary then runs the main that Dispatch finds
// for the name it was started as.
func LinkTools(t *testing.T, dir string, names ...string) {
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
