package runstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

func intp(n int) *int { return &n }

// fullState has a value in every field of the contract.
func fullState() State {
	s := New("0123456789abcdef0123456789abcdef", Identity{ManifestSHA256: "m", TemplateSHA256: "t", ParametersSHA256: "p"})
	s.Tasks["Render/frame=2"] = TaskState{
		State: TaskSucceeded,
		Attempts: []Attempt{
			{N: 1, Started: "2026-12-22T10:00:00.000Z", Ended: "2026-12-22T10:00:03.000Z", Outcome: "failed", ExitCode: intp(255), Reason: "exit_255",
				StdoutLog: "logs/Render/frame=2/attempt-1.stdout.log", StderrLog: "logs/Render/frame=2/attempt-1.stderr.log"},
			{N: 2, Started: "2026-12-22T10:00:05.000Z", Ended: "2026-12-22T10:00:09.000Z", Outcome: "succeeded", ExitCode: intp(0), Reason: "ok",
				StdoutLog: "logs/Render/frame=2/attempt-2.stdout.log", StderrLog: "logs/Render/frame=2/attempt-2.stderr.log"},
		},
		Outputs: []Output{{Path: "output/shot.0002.tif", Size: 12, SHA256: "ab"}},
	}
	s.Tasks["Render/frame=3"] = TaskState{
		State:    TaskFailed,
		Attempts: []Attempt{{N: 1, Started: "a", Ended: "b", Outcome: "failed", Signal: "SIGKILL", Reason: "signal", StdoutLog: "o", StderrLog: "e"}},
		Outputs:  []Output{},
	}
	return s
}

func TestTheStateFileHasTheFieldsOfTheContract(t *testing.T) {
	data, err := Encode(fullState())
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("the state file is not JSON: %v\n%s", err, data)
	}
	for key, want := range map[string]any{"format": "orender-dispatch.runstate", "version": "1.0.0", "run_id": "0123456789abcdef0123456789abcdef"} {
		if doc[key] != want {
			t.Errorf("%s = %v, want %v", key, doc[key], want)
		}
	}
	identity, _ := doc["identity"].(map[string]any)
	for _, key := range []string{"manifest_sha256", "template_sha256", "parameters_sha256"} {
		if _, ok := identity[key]; !ok {
			t.Errorf("identity has no %s: %v", key, identity)
		}
	}
	tasks, _ := doc["tasks"].(map[string]any)
	task, _ := tasks["Render/frame=2"].(map[string]any)
	if task == nil || task["state"] != "succeeded" {
		t.Fatalf("tasks = %v", tasks)
	}
	attempts, _ := task["attempts"].([]any)
	if len(attempts) != 2 {
		t.Fatalf("attempts = %v", attempts)
	}
	attempt, _ := attempts[0].(map[string]any)
	for _, key := range []string{"n", "started", "ended", "outcome", "exit_code", "reason", "stdout_log", "stderr_log"} {
		if _, ok := attempt[key]; !ok {
			t.Errorf("an attempt has no %s: %v", key, attempt)
		}
	}
	outputs, _ := task["outputs"].([]any)
	output, _ := outputs[0].(map[string]any)
	for _, key := range []string{"path", "size", "sha256"} {
		if _, ok := output[key]; !ok {
			t.Errorf("an output has no %s: %v", key, output)
		}
	}
	killed, _ := tasks["Render/frame=3"].(map[string]any)
	if first, _ := killed["attempts"].([]any); len(first) != 1 || first[0].(map[string]any)["signal"] != "SIGKILL" {
		t.Errorf("the attempt killed by a signal: %v", killed)
	}
}

func TestAStateReadsBackAsItWasWritten(t *testing.T) {
	want := fullState()
	data, err := Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read back\n%+v\nwant\n%+v", got, want)
	}
}

func TestADecodeOfWhatIsNotAStateOfThisFormatIsCorrupt(t *testing.T) {
	good, err := Encode(fullState())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		data string
	}{
		{"empty", ""},
		{"not JSON", "state"},
		{"an array", "[]"},
		{"another format", strings.Replace(string(good), "orender-dispatch.runstate", "something.else", 1)},
		{"another major version", strings.Replace(string(good), `"1.0.0"`, `"2.0.0"`, 1)},
		{"no version", strings.Replace(string(good), `"version"`, `"edition"`, 1)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode([]byte(tc.data)); !errors.Is(err, ErrCorrupt) {
				t.Errorf("Decode = %v, want ErrCorrupt", err)
			}
		})
	}
	if _, err := Decode([]byte(strings.Replace(string(good), `"1.0.0"`, `"1.4.0"`, 1))); err != nil {
		t.Errorf("a newer minor version is read: %v", err)
	}
}

func TestACloneSharesNothingWithTheState(t *testing.T) {
	s := fullState()
	c := s.Clone()
	if !reflect.DeepEqual(c, s) {
		t.Fatalf("clone differs:\n%+v\n%+v", c, s)
	}
	task := c.Tasks["Render/frame=2"]
	task.Attempts[0].Reason = "changed"
	task.Outputs[0].Path = "changed"
	c.Tasks["Render/frame=2"] = task
	c.Tasks["new"] = TaskState{}
	*c.Tasks["Render/frame=2"].Attempts[0].ExitCode = 1
	if got := s.Tasks["Render/frame=2"]; got.Attempts[0].Reason != "exit_255" || got.Outputs[0].Path != "output/shot.0002.tif" || len(s.Tasks) != 2 || *got.Attempts[0].ExitCode != 255 {
		t.Errorf("the original changed with its clone: %+v", s)
	}
}

func TestARunIDIs128RandomBitsInHexadecimal(t *testing.T) {
	id, err := NewRunID(bytes.NewReader(bytes.Repeat([]byte{0xab}, 16)))
	if err != nil || id != strings.Repeat("ab", 16) {
		t.Errorf("NewRunID = %q, %v", id, err)
	}
	if _, err := NewRunID(bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Error("a source that gives 3 bytes made an identifier")
	}
}

func TestParametersHashIgnoresFramesThreadsAndHomeAndNothingElse(t *testing.T) {
	base := map[string]string{"Frames": "1-9", "ThreadsPerTask": "2", "OpenRenderHome": "auto", "OutputDir": "output"}
	want := HashParameters(base)
	if len(want) != 64 {
		t.Fatalf("hash %q is not a SHA-256", want)
	}
	same := []map[string]string{
		{"Frames": "1-9", "ThreadsPerTask": "16", "OpenRenderHome": "auto", "OutputDir": "output"},
		{"Frames": "1-9", "ThreadsPerTask": "2", "OpenRenderHome": "/opt/openrender", "OutputDir": "output"},
		{"Frames": "1-9", "OutputDir": "output"},
		{"OutputDir": "output", "OpenRenderHome": "auto", "Frames": "1-9", "ThreadsPerTask": "2"},
		// The frames are not the identity: a run of another range is the same run (FR-039).
		{"Frames": "1-10", "ThreadsPerTask": "2", "OpenRenderHome": "auto", "OutputDir": "output"},
		{"Frames": "4", "ThreadsPerTask": "2", "OpenRenderHome": "auto", "OutputDir": "output"},
	}
	for _, m := range same {
		if got := HashParameters(m); got != want {
			t.Errorf("%v hashes to %s, want %s: it differs only in what the images do not depend on", m, got, want)
		}
	}
	different := []map[string]string{
		{"Frames": "1-9", "ThreadsPerTask": "2", "OpenRenderHome": "auto", "OutputDir": "other"},
		{"Frames": "1-9", "ThreadsPerTask": "2", "OpenRenderHome": "auto", "OutputDir": "output", "Extra": "1"},
		// A name and a value must not run together.
		{"Frames": "1-9", "OutputDi": "routput"},
	}
	for _, m := range different {
		if got := HashParameters(m); got == want {
			t.Errorf("%v hashes like the base, %s", m, got)
		}
	}
}

func TestDescribeGivesTheSizeAndTheSHA256OfAFile(t *testing.T) {
	files := fstest.MapFS{"output/a b é.tif": {Data: []byte("hello")}, "empty": {Data: nil}}
	got, err := Describe(files, "output/a b é.tif")
	want := Output{Path: "output/a b é.tif", Size: 5, SHA256: "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"}
	if err != nil || got != want {
		t.Errorf("Describe = %+v, %v, want %+v", got, err, want)
	}
	if got, err := Describe(files, "empty"); err != nil || got.Size != 0 || got.SHA256 != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("Describe of an empty file = %+v, %v", got, err)
	}
	if _, err := Describe(files, "missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Describe of a missing file = %v, want fs.ErrNotExist", err)
	}
}

// countingFS counts the files opened.
type countingFS struct {
	fs.FS
	opened atomic.Int32
}

func (c *countingFS) Open(name string) (fs.File, error) {
	c.opened.Add(1)
	return c.FS.Open(name)
}

func sha(s string) string { return SHA256Hex([]byte(s)) }

func outputOf(path, content string) Output {
	return Output{Path: path, Size: int64(len(content)), SHA256: sha(content)}
}

func TestResumeSkipsExactlyTheTasksThatAreDoneWithOutputsThatStillMatch(t *testing.T) {
	id := Identity{ManifestSHA256: "m", TemplateSHA256: "t", ParametersSHA256: "p"}
	tasks := []string{"CompileShaders", "BakeTextures", "Render/frame=1", "Render/frame=2", "Render/frame=3", "Render/frame=4", "Render/frame=5", "Render/frame=6", "Render/frame=7", "Render/frame=8"}
	files := fstest.MapFS{
		"generated/shaders/wood.rslo": {Data: []byte("shader")},
		"generated/textures/wood.tx":  {Data: []byte("texture")},
		"output/f1.tif":               {Data: []byte("one")},
		"output/f2.tif":               {Data: []byte("TWO")}, // the same size, other content
		"output/f3.tif":               {Data: []byte("333")}, // the size changed
		// f4 is deleted
		"output/f5.tif":  {Data: []byte("five")},
		"output/f5b.tif": {Data: []byte("zz")}, // one of two outputs is changed
		"output/f6.tif":  {Data: []byte("six")},
		"output/f8.tif":  {Data: []byte("eight")},
	}
	state := New("run", id)
	done := func(outputs ...Output) TaskState { return TaskState{State: TaskSucceeded, Outputs: outputs} }
	state.Tasks = map[string]TaskState{
		"CompileShaders": done(outputOf("generated/shaders/wood.rslo", "shader")),
		"BakeTextures":   done(outputOf("generated/textures/wood.tx", "texture")),
		"Render/frame=1": done(outputOf("output/f1.tif", "one")),
		"Render/frame=2": done(outputOf("output/f2.tif", "two")),
		"Render/frame=3": done(outputOf("output/f3.tif", "33")),
		"Render/frame=4": done(outputOf("output/f4.tif", "four")),
		"Render/frame=5": done(outputOf("output/f5.tif", "five"), outputOf("output/f5b.tif", "yy")),
		"Render/frame=6": {State: TaskFailed, Outputs: []Output{outputOf("output/f6.tif", "six")}},
		"Render/frame=7": done(), // done, with nothing recorded: nothing proves it
		"Render/frame=8": done(outputOf("output/f8.tif", "eight")),
		"Stale/frame=1":  done(outputOf("output/f1.tif", "one")), // a task the run no longer has
	}
	counted := &countingFS{FS: files}
	got, err := Resume(state, id, tasks, counted)
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	want := []string{"CompileShaders", "BakeTextures", "Render/frame=1", "Render/frame=8"}
	if !slices.Equal(got, want) {
		t.Errorf("skipped %q, want %q", got, want)
	}
	if counted.opened.Load() == 0 {
		t.Error("Resume decided without reading a single output")
	}
}

func TestResumeRefusesAStateOfAnotherIdentityAndNamesWhatDiffers(t *testing.T) {
	current := Identity{ManifestSHA256: "m", TemplateSHA256: "t", ParametersSHA256: "p"}
	tests := []struct {
		name    string
		saved   Identity
		differs []string
	}{
		{"another bundle", Identity{ManifestSHA256: "other", TemplateSHA256: "t", ParametersSHA256: "p"}, []string{"manifest.json"}},
		{"a changed template", Identity{ManifestSHA256: "m", TemplateSHA256: "other", ParametersSHA256: "p"}, []string{"template.json"}},
		{"other parameters", Identity{ManifestSHA256: "m", TemplateSHA256: "t", ParametersSHA256: "other"}, []string{"the parameters"}},
		{"everything", Identity{}, []string{"manifest.json", "template.json", "the parameters"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := New("run", tc.saved)
			state.Tasks["Render/frame=1"] = TaskState{State: TaskSucceeded, Outputs: []Output{outputOf("a", "x")}}
			got, err := Resume(state, current, []string{"Render/frame=1"}, fstest.MapFS{"a": {Data: []byte("x")}})
			var refusal *IdentityError
			if !errors.Is(err, ErrIdentity) || !errors.As(err, &refusal) || got != nil {
				t.Fatalf("Resume = %v, %v, want an IdentityError and no task", got, err)
			}
			if !slices.Equal(refusal.Differs, tc.differs) {
				t.Errorf("differs %q, want %q", refusal.Differs, tc.differs)
			}
			for _, name := range tc.differs {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("the message %q does not name %s", err, name)
				}
			}
		})
	}
	if _, err := Resume(New("run", current), current, nil, fstest.MapFS{}); err != nil {
		t.Errorf("the same identity: %v", err)
	}
}
