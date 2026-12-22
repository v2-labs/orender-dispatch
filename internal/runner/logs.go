package runner

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// RunLogName is the name of the human run log in the run directory.
const RunLogName = "run.log"

// OpenRunLog opens <runDir>/run.log for the lines of a run's events, creating the directory. The
// log of an earlier run is kept and continued unless truncate is set (--restart). Pass the file
// as Config.Log: the runner writes to it the line every event has on stderr, so the two are the
// same text.
func OpenRunLog(runDir string, truncate bool) (io.WriteCloser, error) {
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating the run directory: %w", err)
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if truncate {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(filepath.Join(runDir, RunLogName), flags, 0o644)
	if err != nil {
		return nil, fmt.Errorf("opening the run log: %w", err)
	}
	return f, nil
}
