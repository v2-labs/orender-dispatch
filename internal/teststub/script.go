package teststub

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// EnvScript names the environment variable that holds the path of the stub's script file.
const EnvScript = "TESTSTUB_SCRIPT"

// EnvRecord names the environment variable that holds the path of the record file.
const EnvRecord = "TESTSTUB_RECORD"

// grandchildName is the program name under which the stub starts its grandchild.
const grandchildName = "teststub-grandchild"

// FileWrite is a file the stub writes, relative to its working directory.
type FileWrite struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Script says how the stub orender behaves.
type Script struct {
	Exit              int         `json:"exit,omitempty"`
	Version           string      `json:"version,omitempty"`
	Stdout            string      `json:"stdout,omitempty"`
	Stderr            string      `json:"stderr,omitempty"`
	Writes            []FileWrite `json:"writes,omitempty"`
	Empty             []string    `json:"empty,omitempty"`
	Hang              bool        `json:"hang,omitempty"`
	HangSeconds       int         `json:"hang_seconds,omitempty"`
	DieBySignal       string      `json:"die_by_signal,omitempty"`
	IgnoreSIGTERM     bool        `json:"ignore_sigterm,omitempty"`
	SpawnGrandchild   bool        `json:"spawn_grandchild,omitempty"`
	GrandchildPIDFile string      `json:"grandchild_pid_file,omitempty"`
	RecordEnv         []string    `json:"record_env,omitempty"`
}

// Record is what one stub run recorded.
type Record struct {
	PID         int               `json:"pid"`
	Argv        []string          `json:"argv"`
	Cwd         string            `json:"cwd"`
	Env         map[string]string `json:"env"`
	OrenderHome string            `json:"orenderhome"`
	OrenderRC   string            `json:"orenderrc"`
	Stdin       string            `json:"stdin"`
}

// NewScript writes the script to a file in a temporary directory and returns its path.
func NewScript(t *testing.T, s Script) string {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("teststub: encoding the script: %v", err)
	}
	path := filepath.Join(t.TempDir(), "script.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("teststub: writing the script: %v", err)
	}
	return path
}

// ReadRecords reads the records the stub appended to the file at path, one JSON object per line.
// A file that does not exist holds no records.
func ReadRecords(t *testing.T, path string) []Record {
	t.Helper()
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("teststub: reading the records: %v", err)
	}
	defer file.Close()
	var records []Record
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		var record Record
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatalf("teststub: decoding a record %q: %v", scanner.Text(), err)
		}
		records = append(records, record)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("teststub: reading the records: %v", err)
	}
	return records
}
