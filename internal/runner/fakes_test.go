package runner

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// behaviour is what a fake launcher process does.
type behaviour struct {
	exit       int
	signal     string        // dies by this signal as soon as it starts
	hang       bool          // runs until Terminate
	ignoreTerm bool          // survives SIGTERM, so Terminate waits the grace period
	notFound   bool          // the program does not exist
	startErr   error         // Start fails with this
	work       time.Duration // Wait takes this long before the process exits
	stdout     string
	stderr     string
	// onStart acts when the process starts, for example by writing outputs.
	onStart func(StartSpec)
}

// fakeStarter is a ProcessStarter that runs nothing. A program named orender, oshader or
// otexmake answers as the stub would for the script in its environment (so that the process
// contract can run against it); any other program, the launcher, answers as `of` says.
type fakeStarter struct {
	of func(StartSpec) behaviour

	mu          sync.Mutex
	specs       []StartSpec
	current     int
	maxInFlight int
	terminated  []time.Duration
}

func (f *fakeStarter) Start(spec StartSpec) (Process, error) {
	if filepath.Base(spec.Argv[0]) != launcherName {
		p, err := teststub.StartSimulated(teststub.Spec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
		if err != nil {
			if errors.Is(err, teststub.ErrNotFound) {
				return nil, fmt.Errorf("%w: %v", ErrNotFound, err)
			}
			return nil, err
		}
		return simProcess{p}, nil
	}
	b := behaviour{}
	if f.of != nil {
		b = f.of(spec)
	}
	f.mu.Lock()
	f.specs = append(f.specs, spec)
	f.mu.Unlock()
	switch {
	case b.startErr != nil:
		return nil, b.startErr
	case b.notFound:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, spec.Argv[0])
	}
	if b.onStart != nil {
		b.onStart(spec)
	}
	if spec.Stdout != nil {
		fmt.Fprint(spec.Stdout, b.stdout)
	}
	if spec.Stderr != nil {
		fmt.Fprint(spec.Stderr, b.stderr)
	}
	f.mu.Lock()
	f.current++
	f.maxInFlight = max(f.maxInFlight, f.current)
	f.mu.Unlock()
	p := &fakeProcess{f: f, b: b, done: make(chan struct{})}
	if b.signal != "" {
		p.finish(ExitStatus{Signal: b.signal})
	} else if !b.hang && b.work == 0 {
		p.finish(ExitStatus{Exited: true, ExitCode: b.exit})
	}
	return p, nil
}

func (f *fakeStarter) started() []StartSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]StartSpec(nil), f.specs...)
}

func (f *fakeStarter) peak() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.maxInFlight
}

type fakeProcess struct {
	f      *fakeStarter
	b      behaviour
	done   chan struct{}
	once   sync.Once
	status ExitStatus
}

func (p *fakeProcess) finish(s ExitStatus) {
	p.once.Do(func() {
		p.status = s
		p.f.mu.Lock()
		p.f.current--
		p.f.mu.Unlock()
		close(p.done)
	})
}

func (p *fakeProcess) Wait() (ExitStatus, error) {
	if p.b.work > 0 {
		select {
		case <-p.done:
		case <-time.After(p.b.work):
			p.finish(ExitStatus{Exited: true, ExitCode: p.b.exit})
		}
	}
	<-p.done
	return p.status, nil
}

func (p *fakeProcess) Terminate(grace time.Duration) error {
	p.f.mu.Lock()
	p.f.terminated = append(p.f.terminated, grace)
	p.f.mu.Unlock()
	if !p.b.ignoreTerm {
		p.finish(ExitStatus{Signal: "SIGTERM"})
		return nil
	}
	select {
	case <-p.done:
	case <-time.After(grace):
		p.finish(ExitStatus{Signal: "SIGKILL"})
	}
	return nil
}

// simProcess adapts a simulated stub process.
type simProcess struct{ teststub.Proc }

func (p simProcess) Wait() (ExitStatus, error) {
	r, err := p.Proc.Wait()
	return ExitStatus{Exited: r.Exited, ExitCode: r.ExitCode, Signal: r.Signal}, err
}

// stepClock is a Clock that advances one second each time it is read and never sleeps: After
// answers at once and keeps the durations it was asked to wait.
type stepClock struct {
	mu     sync.Mutex
	t      time.Time
	waited []time.Duration
}

func newStepClock() *stepClock { return &stepClock{t: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)} }

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Second)
	return c.t
}

func (c *stepClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waited = append(c.waited, d)
	ch := make(chan time.Time, 1)
	ch <- c.t
	return ch
}

// waits are the durations After was asked to wait, in order.
func (c *stepClock) waits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waited...)
}
