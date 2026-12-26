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

	// NoWrites stops oshader and otexmake from writing their output file, which they do by
	// default.
	NoWrites bool `json:"no_writes,omitempty"`
	// WriteManifestOutputs makes orender write the outputs that manifest.json, in its working
	// directory, lists for the frame it is given (every frame's when it is given none).
	WriteManifestOutputs bool `json:"write_manifest_outputs,omitempty"`
	// WorkMillis is how long the stub takes to "render", between entering and leaving the gauge.
	WorkMillis int `json:"work_millis,omitempty"`
	// Gauge is the path of the concurrency gauge file the stub enters and leaves around its work.
	Gauge string `json:"gauge,omitempty"`
	// CounterDir is a directory of attempt counters, one file for each frame. With it the stub
	// knows which attempt at its frame it is.
	CounterDir string `json:"counter_dir,omitempty"`
	// Cases replace the behaviour of the stub for the frame and attempt they match: the first
	// case that matches wins.
	Cases []Case `json:"cases,omitempty"`
}

// Case is a behaviour for one frame, or one attempt at it. A Frame of nil matches every frame
// (and a run with none); an Attempt of 0 matches every attempt, otherwise only the n-th attempt
// at the frame, which needs the script's CounterDir. The case's Script replaces the script's
// behaviour; the gauge, the counters and the recorded variables stay the script's.
type Case struct {
	Frame   *int   `json:"frame,omitempty"`
	Attempt int    `json:"attempt,omitempty"`
	Script  Script `json:"script"`
}

// ScrubbedVariables are the nine environment variables that the launcher removes from the
// environment of the tools it starts (contracts/launcher.md, "Steps (mode render)" and "Modes
// shaders and textures"). It is a hand-copied list, so that a test does not take it from the
// code under test.
func ScrubbedVariables() []string {
	return []string{"SHADERS", "TEXTURES", "RIBS", "DISPLAYS", "PROCEDURALS", "MODULES", "GEOMETRIES", "SHADERS_INCLUDE", "PPINC"}
}

// Gauge is what the concurrency gauge file recorded.
type Gauge struct {
	// Current is how many stubs were inside the gauge when it was read.
	Current int
	// Max is the largest number that were inside it at once.
	Max int
}

// Record is what one stub run recorded.
type Record struct {
	PID int `json:"pid"`
	// PPID is the process that started the stub: the launcher, for a run through the CLI.
	PPID        int               `json:"ppid"`
	Argv        []string          `json:"argv"`
	Cwd         string            `json:"cwd"`
	Env         map[string]string `json:"env"`
	OrenderHome string            `json:"orenderhome"`
	OrenderRC   string            `json:"orenderrc"`
	Stdin       string            `json:"stdin"`

	// OrenderHomeFiles lists the names in the ORENDERHOME directory when the stub started.
	OrenderHomeFiles []string `json:"orenderhome_files"`
	// Frame is the frame the stub worked out from its arguments, or -1.
	Frame int `json:"frame"`
	// Attempt is the number of the attempt at that frame (1 when the script has no counters).
	Attempt int `json:"attempt"`
}

// NewScript writes the script to a file in a temporary directory and returns its path.
func NewScript(t testing.TB, s Script) string {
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
func ReadRecords(t testing.TB, path string) []Record {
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

// ReadGauge reads the concurrency gauge file at path. A file that does not exist reads as zero.
func ReadGauge(t testing.TB, path string) Gauge {
	t.Helper()
	current, max := readGaugeFile(path)
	return Gauge{Current: current, Max: max}
}
