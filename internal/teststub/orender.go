package teststub

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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
func Orender(args []string) int { return stubMain("orender", args) }

// Oshader is the main of the stub oshader. It works like Orender, and by default it writes the
// object file named after -o.
func Oshader(args []string) int { return stubMain("oshader", args) }

// Otexmake is the main of the stub otexmake. It works like Orender, and by default it writes its
// last argument.
func Otexmake(args []string) int { return stubMain("otexmake", args) }

func stubMain(tool string, args []string) int {
	base, err := loadScript()
	if err != nil {
		return stubFailure(err)
	}
	if tool == "orender" && hasArg(args, "-v") {
		if err := appendRecord(base, args, -1, 0); err != nil {
			return stubFailure(err)
		}
		printVersion(base)
		return 0
	}
	frame := frameOf(args)
	attempt, err := countAttempt(base, frame)
	if err != nil {
		return stubFailure(err)
	}
	script := effective(base, frame, attempt)
	if script.IgnoreSIGTERM {
		// Before the record, which a test waits for: a SIGTERM it sends then must be ignored.
		signal.Ignore(syscall.SIGTERM)
	}
	if err := appendRecord(base, args, frame, attempt); err != nil {
		return stubFailure(err)
	}
	if script.Gauge != "" {
		if err := updateGauge(script.Gauge, +1); err != nil {
			return stubFailure(err)
		}
	}
	fmt.Fprint(os.Stdout, script.Stdout)
	fmt.Fprint(os.Stderr, script.Stderr)
	if script.SpawnGrandchild {
		if err := spawnGrandchild(script); err != nil {
			return stubFailure(err)
		}
	}
	if script.DieBySignal != "" {
		return dieBySignal(script.DieBySignal)
	}
	if script.Hang {
		hang(script)
	}
	if script.WorkMillis > 0 {
		time.Sleep(time.Duration(script.WorkMillis) * time.Millisecond)
	}
	if err := writeOutputs(tool, args, script, frame); err != nil {
		return stubFailure(err)
	}
	if script.Gauge != "" {
		if err := updateGauge(script.Gauge, -1); err != nil {
			return stubFailure(err)
		}
	}
	return script.Exit
}

func stubFailure(err error) int {
	fmt.Fprintf(os.Stderr, "teststub: %v\n", err)
	return exitStubFailure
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
func appendRecord(script Script, args []string, frame, attempt int) error {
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
		PPID:        os.Getppid(),
		Argv:        append([]string{filepath.Base(os.Args[0])}, args...),
		Cwd:         cwd,
		Env:         map[string]string{},
		OrenderHome: os.Getenv("ORENDERHOME"),
		Stdin:       stdinState(),
		Frame:       frame,
		Attempt:     attempt,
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
		if entries, err := os.ReadDir(record.OrenderHome); err == nil {
			for _, entry := range entries {
				record.OrenderHomeFiles = append(record.OrenderHomeFiles, entry.Name())
			}
		}
	}
	if record.OrenderHomeFiles == nil {
		record.OrenderHomeFiles = []string{}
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

// frameNumber is the last run of digits before the extension of a file name, such as the 7 of
// shot.0007.rib or shot.0007.rib.gz.
var frameNumber = regexp.MustCompile(`(\d+)\.[A-Za-z0-9]+(?:\.gz)?$`)

// frameOf works out the frame a run is for: the first number of the -f range, else the number in
// the name of the last argument that is not an option. It is -1 when there is none.
func frameOf(args []string) int {
	for i, arg := range args {
		if arg == "-f" && i+1 < len(args) {
			first, _, _ := strings.Cut(args[i+1], ":")
			if n, err := strconv.Atoi(first); err == nil {
				return n
			}
		}
	}
	for i := len(args) - 1; i >= 0; i-- {
		if strings.HasPrefix(args[i], "-") || (i > 0 && args[i-1] == "-f") {
			continue
		}
		if match := frameNumber.FindStringSubmatch(filepath.Base(args[i])); match != nil {
			if n, err := strconv.Atoi(match[1]); err == nil {
				return n
			}
		}
		break
	}
	return -1
}

// countAttempt counts this run as an attempt at its frame and returns the attempt's number: 1
// when the script has no counter directory.
func countAttempt(script Script, frame int) (int, error) {
	if script.CounterDir == "" {
		return 1, nil
	}
	name := "frame-none"
	if frame >= 0 {
		name = "frame-" + strconv.Itoa(frame)
	}
	file, err := os.OpenFile(filepath.Join(script.CounterDir, name+".count"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, fmt.Errorf("opening the attempt counter: %w", err)
	}
	defer file.Close()
	if _, err := file.Write([]byte("x")); err != nil {
		return 0, fmt.Errorf("counting the attempt: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		return 0, fmt.Errorf("counting the attempt: %w", err)
	}
	return int(info.Size()), nil
}

// effective is the script that applies to a frame and attempt: the first matching case, with
// the parts that belong to the whole run kept from the script.
func effective(base Script, frame, attempt int) Script {
	for _, c := range base.Cases {
		if c.Frame != nil && *c.Frame != frame {
			continue
		}
		if c.Attempt != 0 && c.Attempt != attempt {
			continue
		}
		script := c.Script
		script.Cases = nil
		script.RecordEnv, script.Gauge, script.CounterDir = base.RecordEnv, base.Gauge, base.CounterDir
		script.WriteManifestOutputs, script.Version = base.WriteManifestOutputs, base.Version
		if script.WorkMillis == 0 {
			script.WorkMillis = base.WorkMillis
		}
		return script
	}
	return base
}

// writeOutputs writes the files the stub produces: its tool's output, the outputs of the
// manifest, then the files and empty files of the script.
func writeOutputs(tool string, args []string, script Script, frame int) error {
	if !script.NoWrites {
		if out := toolOutput(tool, args); out != "" {
			if err := writeFile(out, "stub output of "+tool+"\n"); err != nil {
				return err
			}
		}
		if tool == "orender" && script.WriteManifestOutputs {
			if err := writeManifestOutputs(frame); err != nil {
				return err
			}
		}
	}
	return writeFiles(script)
}

// toolOutput is the file a stub tool writes: the value after the last -o for oshader, the last
// argument for otexmake, and none for any other tool.
func toolOutput(tool string, args []string) string {
	switch tool {
	case "oshader":
		for i := len(args) - 2; i >= 0; i-- {
			if args[i] == "-o" {
				return args[i+1]
			}
		}
	case "otexmake":
		if len(args) > 0 {
			return args[len(args)-1]
		}
	}
	return ""
}

// writeManifestOutputs writes the outputs the manifest.json of the working directory lists for
// frame, or for every frame when frame is -1.
func writeManifestOutputs(frame int) error {
	data, err := os.ReadFile("manifest.json")
	if err != nil {
		return fmt.Errorf("reading manifest.json: %w", err)
	}
	var manifest struct {
		Outputs map[string][]string `json:"outputs"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("decoding manifest.json: %w", err)
	}
	for key, paths := range manifest.Outputs {
		if n, err := strconv.Atoi(key); err != nil || (frame >= 0 && n != frame) {
			continue
		}
		for _, path := range paths {
			if err := writeFile(path, "stub image for frame "+key+"\n"); err != nil {
				return err
			}
		}
	}
	return nil
}

// gaugeLockWait is how long a stub waits for the gauge's lock file before it takes the lock to be
// left behind by a stub that was killed.
const gaugeLockWait = time.Second

// updateGauge adds delta to the number of stubs inside the gauge and records the maximum. The
// file holds "current max". The lock is a file created with O_EXCL.
func updateGauge(path string, delta int) error {
	lock := path + ".lock"
	deadline := time.Now().Add(gaugeLockWait)
	for {
		file, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			file.Close()
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("locking the gauge: %w", err)
		}
		if time.Now().After(deadline) {
			_ = os.Remove(lock) // left by a killed stub
			deadline = time.Now().Add(gaugeLockWait)
		}
		time.Sleep(time.Millisecond)
	}
	defer os.Remove(lock)
	current, max := readGaugeFile(path)
	current += delta
	if current > max {
		max = current
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%d %d\n", current, max)), 0o644); err != nil {
		return fmt.Errorf("writing the gauge: %w", err)
	}
	return nil
}

func readGaugeFile(path string) (current, max int) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	if _, err := fmt.Sscanf(string(data), "%d %d", &current, &max); err != nil {
		return 0, 0
	}
	return current, max
}
