package cli_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/cli"
	"github.com/v2-labs/orender-dispatch/internal/runstate"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// pipeScript has frame 1 render for a while and then succeed, and frames 2 and 3 hang. The
// events of frame 1's end come after a reader that left after its start.
func pipeScript() teststub.Script {
	one, two, three := 1, 2, 3
	hang := teststub.Script{Hang: true, HangSeconds: 60}
	return teststub.Script{WriteManifestOutputs: true, Cases: []teststub.Case{
		{Frame: &one, Script: teststub.Script{WriteManifestOutputs: true, WorkMillis: 700}},
		{Frame: &two, Script: hang}, {Frame: &three, Script: hang},
	}}
}

// renderRecords are the records of the orender processes started so far.
func renderRecords(r *runRig) []teststub.Record {
	var out []teststub.Record
	for _, rec := range withoutProbes(readRecordsQuietly(r.record)) {
		if len(rec.Argv) > 0 && rec.Argv[0] == "orender" {
			out = append(out, rec)
		}
	}
	return out
}

// pidGone reports whether no process has the pid, waiting for it up to a deadline.
func pidGone(pid int, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A reader of the progress stream that goes away cancels the run exactly as SIGINT does: the
// running tasks are ended, the state is saved, one line says why on stderr and in the run log,
// and the exit status is 5. The process must not die of SIGPIPE.
func TestARunWhoseProgressReaderLeavesIsCancelledAndExits5(t *testing.T) {
	r := newRunRig(t, "bundle", pipeScript(), nil)
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()
	var stderr bytes.Buffer
	args := append([]string{"run", "--progress", "json", "--grace", "1s"}, append(r.start(t), r.dir)...)
	cmd := exec.Command(filepath.Join(r.tools, "orender-dispatch"), args...)
	cmd.Env = r.env
	cmd.Stdout, cmd.Stderr = pw, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pw.Close() // the child holds the only write end now
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			<-finished
		}
	}()

	// Read events until frame 1 has started, then leave without reading another byte.
	sawStart := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var e struct {
				Kind   string `json:"kind"`
				State  string `json:"state"`
				TaskID string `json:"task_id"`
			}
			if json.Unmarshal([]byte(sc.Text()), &e) == nil && e.Kind == "task" && e.State == "started" && e.TaskID == "Render/frame=1" {
				close(sawStart)
				return
			}
		}
	}()
	select {
	case <-sawStart:
	case <-time.After(30 * time.Second):
		t.Fatalf("the start of frame 1 was never read; stderr:\n%s", stderr.String())
	}
	// Both renders are running (the stream's buffer holds what they caused) before the reader
	// goes: it is frame 1's end, 700 ms on, that finds the stream broken.
	deadline := time.Now().Add(20 * time.Second)
	for len(renderRecords(r)) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("%d renders were recorded, want 2", len(renderRecords(r)))
		}
		time.Sleep(20 * time.Millisecond)
	}
	pr.Close()

	select {
	case err := <-finished:
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			t.Fatalf("the process died of the signal %v (SIGPIPE?); stderr:\n%s", ws.Signal(), stderr.String())
		}
		if code := cmd.ProcessState.ExitCode(); code != 5 {
			t.Fatalf("exit %d, want 5; stderr:\n%s", code, stderr.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("the run did not end after its progress reader left; stderr:\n%s", stderr.String())
	}

	// One line, naming the cause, on stderr and in the run log.
	var lines []string
	for _, line := range strings.Split(stderr.String(), "\n") {
		if strings.Contains(line, "progress output failed") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "broken pipe") || !strings.Contains(lines[0], "cancelled") {
		t.Errorf("stderr has the lines %q about the progress output, want one that says broken pipe and cancelled\n%s", lines, stderr.String())
	}
	runLog, err := os.ReadFile(filepath.Join(r.dir, "run", "run.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(runLog), "progress output failed") != 1 {
		t.Errorf("run.log holds the line %d times, want once:\n%s", strings.Count(string(runLog), "progress output failed"), runLog)
	}

	// The state was saved and says what did not finish.
	state := r.loadState(t, filepath.Join(r.dir, "run"))
	if got := state.Tasks["Render/frame=2"]; got.State == runstate.TaskSucceeded {
		t.Errorf("frame 2 = %+v, want it not done", got)
	}
	if got := state.Tasks["Render/frame=3"]; got.State == runstate.TaskSucceeded {
		t.Errorf("frame 3 = %+v, want it not done", got)
	}

	// No launcher and no stub survives.
	for _, rec := range renderRecords(r) {
		for _, pid := range []int{rec.PID, rec.PPID} {
			if pid > 1 && pid != os.Getpid() && !pidGone(pid, 10*time.Second) {
				t.Errorf("process %d (of %v, parent %d) is still alive", pid, rec.Argv, rec.PPID)
			}
		}
	}
	if !pidGone(cmd.Process.Pid, time.Second) {
		t.Errorf("orender-dispatch %d is still alive", cmd.Process.Pid)
	}
}

// brokenStdout is a stdout whose reader left.
type brokenStdout struct{ writes int }

func (b *brokenStdout) Write(p []byte) (int, error) {
	b.writes++
	return 0, errors.New("write |1: broken pipe")
}

var _ io.Writer = (*brokenStdout)(nil)

func TestAProgressStreamThatFailsOnItsFirstLineCancelsTheRunBeforeAnyTaskStarts(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	var stderr bytes.Buffer
	out := &brokenStdout{}
	args := append([]string{"orender-dispatch", "run", "--progress", "json"}, append(r.start(t), r.dir)...)
	code := cli.Main(args, cli.Streams{In: strings.NewReader(""), Out: out, Err: &stderr}, r.deps())
	if code != 5 {
		t.Fatalf("exit %d, want 5\n%s", code, stderr.String())
	}
	if out.writes != 1 {
		t.Errorf("%d writes to a stream that failed on the first, want 1: nothing is written after a failure", out.writes)
	}
	if !strings.Contains(stderr.String(), "progress output failed (write |1: broken pipe)") {
		t.Errorf("stderr lacks the line:\n%s", stderr.String())
	}
	if n := len(withoutProbes(readRecordsQuietly(r.record))); n != 0 {
		t.Errorf("%d tools started after the stream broke on the first event", n)
	}
	if !strings.Contains(stderr.String(), "the run is cancelled") {
		t.Errorf("stderr does not say the run is cancelled:\n%s", stderr.String())
	}
	// Human mode is unchanged: the text goes to stderr and a broken stdout is not looked at.
	r2 := newRunRig(t, "bundle", okScript(), nil)
	var stderr2 bytes.Buffer
	out2 := &brokenStdout{}
	args2 := append([]string{"orender-dispatch", "run"}, append(r2.start(t), r2.dir)...)
	if code := cli.Main(args2, cli.Streams{In: strings.NewReader(""), Out: out2, Err: &stderr2}, r2.deps()); code != 0 || out2.writes != 0 {
		t.Errorf("human mode: exit %d, %d writes to stdout\n%s", code, out2.writes, stderr2.String())
	}
}

// endFailingStdout accepts every line except the run's own end.
type endFailingStdout struct{ lines int }

func (w *endFailingStdout) Write(p []byte) (int, error) {
	if strings.Contains(string(p), `"kind":"run"`) && strings.Contains(string(p), `"state":"succeeded"`) {
		return 0, errors.New("write |1: broken pipe")
	}
	w.lines++
	return len(p), nil
}

func TestAProgressStreamThatFailsOnTheRunsLastLineIsReportedButCancelsNothing(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	var stderr bytes.Buffer
	out := &endFailingStdout{}
	args := append([]string{"orender-dispatch", "run", "--progress", "json"}, append(r.start(t), r.dir)...)
	code := cli.Main(args, cli.Streams{In: strings.NewReader(""), Out: out, Err: &stderr}, r.deps())
	if code != 0 {
		t.Fatalf("exit %d, want the tasks' own 0\n%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "orender-dispatch run: the progress output failed (write |1: broken pipe)\n") {
		t.Errorf("stderr lacks the line:\n%s", stderr.String())
	}
	if strings.Contains(stderr.String(), "the run is cancelled") {
		t.Errorf("stderr says the run was cancelled, and every task had ended:\n%s", stderr.String())
	}
	runLog, err := os.ReadFile(filepath.Join(r.dir, "run", "run.log"))
	if err != nil || strings.Count(string(runLog), "progress output failed") != 1 || strings.Contains(string(runLog), "is cancelled") {
		t.Errorf("run.log: %v\n%s", err, runLog)
	}
}
