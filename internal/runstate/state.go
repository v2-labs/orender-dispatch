package runstate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
)

// The identification of a state file (data-model.md, "Run state file").
const (
	Format  = "orender-dispatch.runstate"
	Version = "1.0.0"
)

// The states of a task in the file.
const (
	TaskQueued    = "queued"
	TaskRetrying  = "retrying"
	TaskSucceeded = "succeeded"
	TaskFailed    = "failed"
	TaskCancelled = "cancelled"
)

// Errors a store and the resume decision give.
var (
	// ErrNoState: nothing has been saved.
	ErrNoState = errors.New("runstate: no state")
	// ErrCorrupt: the file is not a state this tool can read.
	ErrCorrupt = errors.New("runstate: the state file cannot be used")
	// ErrIdentity: the state belongs to another bundle, template or parameters.
	ErrIdentity = errors.New("runstate: the state belongs to a different run")
)

// Identity says which bundle, template and parameters a state belongs to.
type Identity struct {
	ManifestSHA256   string `json:"manifest_sha256"`
	TemplateSHA256   string `json:"template_sha256"`
	ParametersSHA256 string `json:"parameters_sha256"`
}

// Output is a file a task wrote, as it was after the attempt.
type Output struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Attempt is one attempt at a task.
type Attempt struct {
	N         int    `json:"n"`
	Started   string `json:"started"`
	Ended     string `json:"ended"`
	Outcome   string `json:"outcome"`
	ExitCode  *int   `json:"exit_code"`
	Signal    string `json:"signal,omitempty"`
	Reason    string `json:"reason"`
	StdoutLog string `json:"stdout_log"`
	StderrLog string `json:"stderr_log"`
}

// TaskState is what the file records of a task.
type TaskState struct {
	State    string    `json:"state"`
	Attempts []Attempt `json:"attempts"`
	Outputs  []Output  `json:"outputs"`
}

// State is the content of the state file.
type State struct {
	Format   string               `json:"format"`
	Version  string               `json:"version"`
	RunID    string               `json:"run_id"`
	Identity Identity             `json:"identity"`
	Tasks    map[string]TaskState `json:"tasks"`
}

// New returns the state of a run that has not started any task.
func New(runID string, identity Identity) State {
	return State{Format: Format, Version: Version, RunID: runID, Identity: identity, Tasks: map[string]TaskState{}}
}

// Clone is a deep copy of the state. A nil slice stays nil and an empty one stays empty.
func (s State) Clone() State {
	c := s
	if s.Tasks == nil {
		return c
	}
	c.Tasks = make(map[string]TaskState, len(s.Tasks))
	for id, t := range s.Tasks {
		c.Tasks[id] = t.Clone()
	}
	return c
}

// Clone is a deep copy of the task's state.
func (t TaskState) Clone() TaskState {
	c := t
	if t.Attempts != nil {
		c.Attempts = make([]Attempt, len(t.Attempts))
		for i, a := range t.Attempts {
			if a.ExitCode != nil {
				code := *a.ExitCode
				a.ExitCode = &code
			}
			c.Attempts[i] = a
		}
	}
	if t.Outputs != nil {
		c.Outputs = slices.Clone(t.Outputs)
	}
	return c
}

// Encode writes the state as the JSON of the state file: indented, one trailing newline, and
// lists that have nothing in them as [] and never null.
func Encode(s State) ([]byte, error) {
	c := s.Clone()
	if c.Tasks == nil {
		c.Tasks = map[string]TaskState{}
	}
	for id, t := range c.Tasks {
		if t.Attempts == nil {
			t.Attempts = []Attempt{}
		}
		if t.Outputs == nil {
			t.Outputs = []Output{}
		}
		c.Tasks[id] = t
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(c); err != nil {
		return nil, fmt.Errorf("encoding the run state: %w", err)
	}
	return b.Bytes(), nil
}

// Decode reads a state file. A file that is not a state of this format and major version is an
// error that wraps ErrCorrupt; a newer minor version is read.
func Decode(data []byte) (State, error) {
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if s.Format != Format {
		return State{}, fmt.Errorf("%w: the format is %q, not %q", ErrCorrupt, s.Format, Format)
	}
	if major, _, _ := strings.Cut(s.Version, "."); major != "1" {
		return State{}, fmt.Errorf("%w: the version is %q, this tool reads %s", ErrCorrupt, s.Version, Version)
	}
	if s.Tasks == nil {
		s.Tasks = map[string]TaskState{}
	}
	return s, nil
}

// NewRunID returns a random 128-bit identifier as 32 hexadecimal digits, read from r.
func NewRunID(r io.Reader) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", fmt.Errorf("making a run identifier: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// notIdentity reports whether a parameter is not part of the identity of a run.
func notIdentity(name string) bool {
	switch name {
	case "Frames", "ThreadsPerTask", "OpenRenderHome":
		return true
	}
	return false
}

// HashParameters is the SHA-256 of the effective parameter values, in hexadecimal. The values of
// Frames, ThreadsPerTask and OpenRenderHome are left out: the frames only say which tasks there
// are (a run of another range resumes the same state, FR-039), and the other two do not change
// the images.
func HashParameters(values map[string]string) string {
	names := make([]string, 0, len(values))
	for name := range values {
		if !notIdentity(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	h := sha256.New()
	for _, name := range names {
		io.WriteString(h, strconv.Quote(name)+"="+strconv.Quote(values[name])+"\n")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SHA256Hex is the SHA-256 of data, in hexadecimal.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Describe reads the file name in fsys and returns its size and SHA-256. The content is streamed.
func Describe(fsys fs.FS, name string) (Output, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return Output{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return Output{}, fmt.Errorf("reading %s: %w", name, err)
	}
	return Output{Path: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// IdentityError is a refusal: it lists which parts of the identity differ.
type IdentityError struct{ Differs []string }

// Error names the parts of the identity that differ.
func (e *IdentityError) Error() string {
	return "the saved state belongs to a different run: " + strings.Join(e.Differs, ", ") + " differ"
}

// Is makes the error match ErrIdentity.
func (e *IdentityError) Is(target error) bool { return target == ErrIdentity }

// Resume decides which of the tasks are done: it returns the ids, in the order of taskIDs, of the
// tasks that the state records as succeeded, with at least one output, and whose every output
// still exists in files with the recorded size and SHA-256. A state of a different identity is
// refused with an *IdentityError. A task the state has not seen, or saw end any other way, is
// not in the answer, so it is run.
func Resume(prev State, current Identity, taskIDs []string, files fs.FS) ([]string, error) {
	var differs []string
	if prev.Identity.ManifestSHA256 != current.ManifestSHA256 {
		differs = append(differs, "manifest.json")
	}
	if prev.Identity.TemplateSHA256 != current.TemplateSHA256 {
		differs = append(differs, "template.json")
	}
	if prev.Identity.ParametersSHA256 != current.ParametersSHA256 {
		differs = append(differs, "the parameters")
	}
	if len(differs) > 0 {
		return nil, &IdentityError{Differs: differs}
	}
	var done []string
	for _, id := range taskIDs {
		if OutputsMatch(prev.Tasks[id], files) {
			done = append(done, id)
		}
	}
	return done, nil
}

// OutputsMatch reports whether the task is recorded as succeeded, has recorded outputs, and
// every one of them still has its recorded size and SHA-256 in files.
func OutputsMatch(t TaskState, files fs.FS) bool {
	if t.State != TaskSucceeded || len(t.Outputs) == 0 {
		return false
	}
	for _, want := range t.Outputs {
		got, err := Describe(files, want.Path)
		if err != nil || got != want {
			return false
		}
	}
	return true
}
