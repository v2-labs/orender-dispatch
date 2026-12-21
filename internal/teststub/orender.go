package teststub

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// defaultHang is how long a hanging stub waits when its script gives no time. It bounds the
// life of a stub that a failed test leaves behind.
const defaultHang = 120 * time.Second

// stdinWait is how long the stub waits to learn whether its standard input is at end of file.
const stdinWait = time.Second

// exitStubFailure is the exit status of a stub that cannot do what its script asks.
const exitStubFailure = 70

// Orender is the main of the stub orender. It does what the script named by EnvScript says and
// records its arguments, working directory and chosen environment in the file named by EnvRecord.
func Orender(args []string) int {
	script, err := loadScript()
	if err != nil {
		fmt.Fprintf(os.Stderr, "teststub: %v\n", err)
		return exitStubFailure
	}
	if err := appendRecord(script, args); err != nil {
		fmt.Fprintf(os.Stderr, "teststub: %v\n", err)
		return exitStubFailure
	}
	if hasArg(args, "-v") {
		printVersion(script)
		return 0
	}
	fmt.Fprint(os.Stdout, script.Stdout)
	fmt.Fprint(os.Stderr, script.Stderr)
	if err := writeFiles(script); err != nil {
		fmt.Fprintf(os.Stderr, "teststub: %v\n", err)
		return exitStubFailure
	}
	if script.SpawnGrandchild {
		if err := spawnGrandchild(script); err != nil {
			fmt.Fprintf(os.Stderr, "teststub: %v\n", err)
			return exitStubFailure
		}
	}
	if script.IgnoreSIGTERM {
		signal.Ignore(syscall.SIGTERM)
	}
	if script.DieBySignal != "" {
		return dieBySignal(script.DieBySignal)
	}
	if script.Hang {
		hang(script)
	}
	return script.Exit
}

func loadScript() (Script, error) {
	var script Script
	path := os.Getenv(EnvScript)
	if path == "" {
		return script, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return script, fmt.Errorf("reading the script: %w", err)
	}
	if err := json.Unmarshal(data, &script); err != nil {
		return script, fmt.Errorf("decoding the script: %w", err)
	}
	return script, nil
}

func hasArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func printVersion(script Script) {
	version := script.Version
	if version == "" {
		version = "1.0.0"
	}
	fmt.Println("orender - A RenderMan CLI Renderer")
	fmt.Printf("openRender - Open Rendering Tools %s (Adheres to the RenderMan Standard)\n", version)
}

// appendRecord appends one JSON line to the record file with a single write, so that stubs
// running at the same time do not interleave their lines.
func appendRecord(script Script, args []string) error {
	path := os.Getenv(EnvRecord)
	if path == "" {
		return nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("working directory: %w", err)
	}
	record := Record{
		PID:         os.Getpid(),
		Argv:        append([]string{filepath.Base(os.Args[0])}, args...),
		Cwd:         cwd,
		Env:         map[string]string{},
		OrenderHome: os.Getenv("ORENDERHOME"),
		Stdin:       stdinState(),
	}
	for _, name := range script.RecordEnv {
		if value, ok := os.LookupEnv(name); ok {
			record.Env[name] = value
		}
	}
	if record.OrenderHome != "" {
		if rc, err := os.ReadFile(filepath.Join(record.OrenderHome, ".orenderrc")); err == nil {
			record.OrenderRC = string(rc)
		}
	}
	line, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encoding the record: %w", err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("opening the record file: %w", err)
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		file.Close()
		return fmt.Errorf("writing the record: %w", err)
	}
	return file.Close()
}

// stdinState reports "eof" when standard input is at end of file at once, and "open" when it
// is not, so a test can tell /dev/null from a pipe.
func stdinState() string {
	answer := make(chan string, 1)
	go func() {
		var one [1]byte
		n, err := os.Stdin.Read(one[:])
		switch {
		case n > 0:
			answer <- "data"
		case err == io.EOF:
			answer <- "eof"
		default:
			answer <- "error"
		}
	}()
	select {
	case state := <-answer:
		return state
	case <-time.After(stdinWait):
		return "open"
	}
}

func writeFiles(script Script) error {
	for _, file := range script.Writes {
		if err := writeFile(file.Path, file.Content); err != nil {
			return err
		}
	}
	for _, path := range script.Empty {
		if err := writeFile(path, ""); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating the directory of %s: %w", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// spawnGrandchild starts a process that stays in the stub's process group, and writes its pid
// to the file the script names.
func spawnGrandchild(script Script) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("finding the test binary: %w", err)
	}
	cmd := &exec.Cmd{Path: self, Args: []string{grandchildName}, Env: os.Environ()}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting the grandchild: %w", err)
	}
	if script.GrandchildPIDFile == "" {
		return nil
	}
	if err := os.WriteFile(script.GrandchildPIDFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o644); err != nil {
		return fmt.Errorf("writing the grandchild pid: %w", err)
	}
	return nil
}

// grandchild waits until it is signalled, or for the bound that protects against leaks.
func grandchild([]string) int {
	time.Sleep(defaultHang)
	return 0
}

func hang(script Script) {
	limit := defaultHang
	if script.HangSeconds > 0 {
		limit = time.Duration(script.HangSeconds) * time.Second
	}
	time.Sleep(limit)
}

func dieBySignal(name string) int {
	signals := map[string]syscall.Signal{
		"SIGKILL": syscall.SIGKILL, "SIGTERM": syscall.SIGTERM, "SIGINT": syscall.SIGINT,
		"SIGHUP": syscall.SIGHUP, "SIGQUIT": syscall.SIGQUIT,
	}
	sig, ok := signals[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "teststub: unknown signal %q\n", name)
		return exitStubFailure
	}
	if err := syscall.Kill(os.Getpid(), sig); err != nil {
		fmt.Fprintf(os.Stderr, "teststub: %v\n", err)
		return exitStubFailure
	}
	time.Sleep(5 * time.Second)
	return exitStubFailure
}
