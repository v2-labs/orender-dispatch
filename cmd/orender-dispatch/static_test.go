package main

import (
	"context"
	"debug/elf"
	"debug/macho"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// binaryInfo is what the static-link policy reads from a built binary (FR-046, SC-011, P-15).
type binaryInfo struct {
	// Kind is "elf" or "macho".
	Kind string
	// Interpreter is the ELF program interpreter (PT_INTERP), or "".
	Interpreter string
	// Libraries are the libraries the binary needs: DT_NEEDED for an ELF file, the imported
	// libraries (LC_LOAD_DYLIB and its variants) for a Mach-O file.
	Libraries []string
}

// macOSSystemLibraries are the only libraries a macOS binary may import. libSystem is the one
// P-15 names. libresolv is imported by every Go binary for macOS, cgo or not, because the
// standard library's internal/syscall/unix (which os imports) binds res_9_nsearch and its two
// companions to it with //go:cgo_import_dynamic; both ship with the operating system.
// OPEN QUESTION Q1 (report to the maintainer): P-15, FR-046, SC-011 and quickstart section 2 say
// "only libSystem"; the build cannot meet that.
var macOSSystemLibraries = []string{"/usr/lib/libSystem.B.dylib", "/usr/lib/libresolv.9.dylib"}

// staticViolations reports how info breaks the policy, one reason per violation: a Linux binary
// has no program interpreter and needs no library, and a macOS binary imports only the system
// libraries of macOSSystemLibraries.
// A binary of a kind it does not know is a violation, so an empty info cannot pass.
func staticViolations(info binaryInfo) []string {
	var violations []string
	switch info.Kind {
	case "elf", "macho":
	default:
		return []string{fmt.Sprintf("the binary is of kind %q, which the check does not know", info.Kind)}
	}
	if info.Interpreter != "" {
		violations = append(violations, fmt.Sprintf("has the program interpreter %q (PT_INTERP): the binary is not static", info.Interpreter))
	}
	for _, lib := range info.Libraries {
		if info.Kind == "macho" && slices.Contains(macOSSystemLibraries, lib) {
			continue
		}
		violations = append(violations, fmt.Sprintf("needs the library %q: the binary is not static", lib))
	}
	return violations
}

// inspectBinary opens the file with debug/elf or debug/macho by the format it is meant to have
// and returns what the policy reads, with the number of program headers or load commands it
// read (a binary that yields none was not read).
func inspectBinary(file, kind string) (info binaryInfo, units int, err error) {
	info.Kind = kind
	switch kind {
	case "elf":
		f, err := elf.Open(file)
		if err != nil {
			return info, 0, err
		}
		defer f.Close()
		for _, prog := range f.Progs {
			if prog.Type != elf.PT_INTERP {
				continue
			}
			data, err := io.ReadAll(prog.Open())
			if err != nil {
				return info, 0, fmt.Errorf("reading PT_INTERP: %w", err)
			}
			info.Interpreter = strings.TrimRight(string(data), "\x00")
		}
		if info.Libraries, err = f.ImportedLibraries(); err != nil {
			return info, 0, fmt.Errorf("reading DT_NEEDED: %w", err)
		}
		return info, len(f.Progs), nil
	case "macho":
		f, err := macho.Open(file)
		if err != nil {
			return info, 0, err
		}
		defer f.Close()
		if info.Libraries, err = f.ImportedLibraries(); err != nil {
			return info, 0, fmt.Errorf("reading the imported libraries: %w", err)
		}
		return info, len(f.Loads), nil
	}
	return info, 0, fmt.Errorf("unknown binary kind %q", kind)
}

func TestStaticViolationsPolicy(t *testing.T) {
	tests := []struct {
		name string
		info binaryInfo
		want int // the number of violations
	}{
		{"a clean ELF binary", binaryInfo{Kind: "elf"}, 0},
		{"a clean Mach-O binary with libSystem", binaryInfo{Kind: "macho", Libraries: []string{"/usr/lib/libSystem.B.dylib"}}, 0},
		{"a clean Mach-O binary with no import", binaryInfo{Kind: "macho"}, 0},
		{"an ELF binary with a program interpreter", binaryInfo{Kind: "elf", Interpreter: "/lib64/ld-linux-x86-64.so.2"}, 1},
		{"an ELF binary that needs a library", binaryInfo{Kind: "elf", Libraries: []string{"libc.so.6"}}, 1},
		{"an ELF binary with an interpreter and two libraries", binaryInfo{Kind: "elf", Interpreter: "/lib/ld.so", Libraries: []string{"libc.so.6", "libpthread.so.0"}}, 3},
		{"a Mach-O binary that imports libSystem and libresolv, as every Go binary does", binaryInfo{Kind: "macho", Libraries: []string{"/usr/lib/libSystem.B.dylib", "/usr/lib/libresolv.9.dylib"}}, 0},
		{"a Mach-O binary that imports another system library", binaryInfo{Kind: "macho", Libraries: []string{"/usr/lib/libSystem.B.dylib", "/usr/lib/libz.1.dylib"}}, 1},
		{"a Mach-O binary that imports a framework", binaryInfo{Kind: "macho", Libraries: []string{"/usr/lib/libSystem.B.dylib", "/System/Library/Frameworks/Security.framework/Versions/A/Security"}}, 1},
		{"a Mach-O binary that imports a libresolv look-alike", binaryInfo{Kind: "macho", Libraries: []string{"/tmp/libresolv.9.dylib"}}, 1},
		{"a Mach-O binary that imports a library of its own", binaryInfo{Kind: "macho", Libraries: []string{"@rpath/libfoo.dylib"}}, 1},
		{"a Mach-O binary that imports a libSystem look-alike", binaryInfo{Kind: "macho", Libraries: []string{"/tmp/libSystem.B.dylib"}}, 1},
		{"a Mach-O binary with an interpreter field", binaryInfo{Kind: "macho", Interpreter: "/usr/lib/dyld"}, 1},
		{"a binary of an unknown kind", binaryInfo{}, 1},
		{"a binary of another kind", binaryInfo{Kind: "pe"}, 1},
	}
	if len(tests) == 0 {
		t.Fatal("the table is empty")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := staticViolations(tc.info)
			if len(got) != tc.want {
				t.Fatalf("staticViolations(%+v) = %q, want %d violation(s)", tc.info, got, tc.want)
			}
			for _, v := range got {
				if strings.TrimSpace(v) == "" {
					t.Errorf("a violation with no reason: %q", got)
				}
			}
		})
	}
}

// target is one of the three build targets of SC-011.
type target struct {
	goos, goarch, kind string
}

var staticTargets = []target{
	{"darwin", "arm64", "macho"},
	{"linux", "amd64", "elf"},
	{"linux", "arm64", "elf"},
}

// goTool is the go command of the toolchain that built this test. Tests and the build never
// call git: the build runs with -buildvcs=false.
func goTool(t *testing.T) string {
	t.Helper()
	candidate := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	found, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("no go command found (GOROOT %q has none, and none is on PATH)", runtime.GOROOT())
	}
	return found
}

func TestBuiltBinariesAreStaticOnEveryTarget(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: the static-link check builds the command for three targets")
	}
	root := moduleRoot(t)
	goBin := goTool(t)
	for _, tg := range staticTargets {
		t.Run(tg.goos+"-"+tg.goarch, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "orender-dispatch")
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
			defer cancel()
			// Directly, never through cpujob: the suite already holds the lock. -p 2 keeps the
			// build light.
			cmd := exec.CommandContext(ctx, goBin, "-C", root, "build", "-p", "2", "-buildvcs=false", "-o", out, "./cmd/orender-dispatch")
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+tg.goos, "GOARCH="+tg.goarch)
			if combined, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go build for %s/%s: %v\n%s", tg.goos, tg.goarch, err, combined)
			}
			info, units, err := inspectBinary(out, tg.kind)
			if err != nil {
				t.Fatalf("opening the %s binary: %v", tg.kind, err)
			}
			if units == 0 {
				t.Fatalf("read no program header or load command of the %s binary: the check read nothing", tg.kind)
			}
			if info.Kind != tg.kind {
				t.Fatalf("the binary is of kind %q, want %q", info.Kind, tg.kind)
			}
			for _, v := range staticViolations(info) {
				t.Errorf("%s/%s: %s", tg.goos, tg.goarch, v)
			}
			t.Logf("%s/%s: %s, %d headers or load commands read, interpreter %q, libraries %v", tg.goos, tg.goarch, tg.kind, units, info.Interpreter, info.Libraries)
		})
	}
}
