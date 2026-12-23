package bundle

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// driverFileSuffix ends the name of a display driver file.
const driverFileSuffix = ".dsply"

// driverlessDisplayTypes are the Display types that need no driver file: orender maps the aliases
// to its file driver and builds the deep shadow output in (contracts/bundle-format.md, P-28).
func driverlessDisplayTypes() []string {
	return []string{"file", "tiff", "png", "shadow", "zfile", "tsm"}
}

// driverDisplayTypes are the other types of the built-in list: each needs its driver file, which
// an install may or may not ship.
func driverDisplayTypes() []string {
	return []string{"openexr", "rgbe", "oiio", "framebuffer"}
}

// StandardDisplayTypes returns the Display types that are standard (P-28). With an install, they
// are the types that need no driver file and the base name of every *.dsply file in the install's
// display directories (an unreadable directory adds none). With nil they are the ten of the
// built-in list. The comparison against the set is exact and case-sensitive; see DisplayNative.
func StandardDisplayTypes(install *openrender.Install) map[string]bool {
	return standardDisplayTypes(install, os.ReadDir)
}

// standardDisplayTypes is StandardDisplayTypes over a directory reader.
func standardDisplayTypes(install *openrender.Install, readDir func(string) ([]fs.DirEntry, error)) map[string]bool {
	set := map[string]bool{}
	for _, name := range driverlessDisplayTypes() {
		set[name] = true
	}
	if install == nil {
		for _, name := range driverDisplayTypes() {
			set[name] = true
		}
		return set
	}
	for _, dir := range install.SearchDirs[openrender.SearchDisplay] {
		entries, err := readDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name, isDriver := strings.CutSuffix(entry.Name(), driverFileSuffix)
			if isDriver && name != "" && !entry.IsDir() {
				set[name] = true
			}
		}
	}
	return set
}

// DisplayNative returns a display-type flag for each Display use whose type is not standard
// against install (nil: the built-in list). A type that contains a slash is never standard,
// because orender opens such a name as a path.
func DisplayNative(uses []DisplayUse, install *openrender.Install) []NativeFlag {
	standard := StandardDisplayTypes(install)
	var flags []NativeFlag
	for _, use := range uses {
		if !IsStandardDisplayType(standard, use.Type) {
			flags = append(flags, NativeFlag{Path: use.File, Kind: KindDisplayType, Statement: DisplayStatement(use)})
		}
	}
	return flags
}

// IsStandardDisplayType is the exact, case-sensitive membership test of orender's own strcmp. A
// type that contains a slash is never standard, whatever the set holds.
func IsStandardDisplayType(standard map[string]bool, typ string) bool {
	return !strings.Contains(typ, "/") && standard[typ]
}

// libraryNameSuffixes are the file names the manifest flags whatever their content: shared
// objects, dynamic libraries and display drivers. They are compared without regard to case,
// because a case-insensitive file system loads a library by either spelling.
func libraryNameSuffixes() []string { return []string{".so", ".dylib", driverFileSuffix} }

// isLibraryName says whether the path names a library: it ends in one of libraryNameSuffixes, or
// in ".so" followed by one or more numeric version parts (libfoo.so.1, libfoo.so.1.2). The
// comparison ignores case. "libfoo.so.x", "libfoo.so1" and "libfoo.so.1x" are not library names.
func isLibraryName(p string) bool {
	lower := strings.ToLower(p)
	for _, suffix := range libraryNameSuffixes() {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	rest := lower
	for {
		dot := strings.LastIndexByte(rest, '.')
		if dot < 0 || !isDecimal(rest[dot+1:]) {
			break
		}
		rest = rest[:dot]
		if strings.HasSuffix(rest, ".so") {
			return true
		}
	}
	return false
}

// isDecimal reports whether s is one or more ASCII digits.
func isDecimal(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// nativeFileFlags returns the flags of the files at paths of fsys: a file whose first bytes are
// the magic number of an ELF or Mach-O file that debug/elf or debug/macho then accepts, and a
// file named like a library. A file that holds both gives both flags. A path that cannot be opened
// or read is an error. Only the first four bytes of a file are read unless they match.
func nativeFileFlags(fsys fs.FS, paths []string) ([]NativeFlag, error) {
	var flags []NativeFlag
	for _, p := range paths {
		kind, err := binaryKind(fsys, p)
		if err != nil {
			return nil, err
		}
		if kind != "" {
			flags = append(flags, NativeFlag{Path: p, Kind: kind})
		}
		if isLibraryName(p) {
			flags = append(flags, NativeFlag{Path: p, Kind: KindLibraryName})
		}
	}
	sortNative(flags)
	return flags, nil
}

// binaryKind says whether the file at p is an ELF file (KindELF) or a Mach-O one (KindMachO),
// by its magic number confirmed by the standard library's reader, and "" when it is neither.
// The confirmation matters for 0xcafebabe, which starts a universal Mach-O binary and a Java
// class file alike.
func binaryKind(fsys fs.FS, p string) (string, error) {
	file, err := fsys.Open(p)
	if err != nil {
		return "", fmt.Errorf("bundle: opening %s: %w", p, err)
	}
	defer file.Close()
	magic := make([]byte, 4)
	if n, err := io.ReadFull(file, magic); err != nil {
		if n < len(magic) && (err == io.EOF || err == io.ErrUnexpectedEOF) {
			return "", nil // too short to be a binary
		}
		return "", fmt.Errorf("bundle: reading %s: %w", p, err)
	}
	var confirm func(io.ReaderAt) error
	var kind string
	switch {
	case bytes.Equal(magic, []byte("\x7fELF")):
		kind, confirm = KindELF, func(r io.ReaderAt) error { _, err := elf.NewFile(r); return err }
	case isThinMachO(magic):
		kind, confirm = KindMachO, func(r io.ReaderAt) error { _, err := macho.NewFile(r); return err }
	case bytes.Equal(magic, []byte{0xca, 0xfe, 0xba, 0xbe}):
		kind, confirm = KindMachO, func(r io.ReaderAt) error { _, err := macho.NewFatFile(r); return err }
	default:
		return "", nil
	}
	at, err := readerAt(fsys, p, file)
	if err != nil {
		return "", err
	}
	if confirm(at) != nil {
		return "", nil
	}
	return kind, nil
}

// isThinMachO reports whether the four bytes are the magic number of a 32-bit or 64-bit Mach-O
// file, in either byte order.
func isThinMachO(magic []byte) bool {
	for _, m := range [][]byte{{0xfe, 0xed, 0xfa, 0xce}, {0xfe, 0xed, 0xfa, 0xcf}, {0xce, 0xfa, 0xed, 0xfe}, {0xcf, 0xfa, 0xed, 0xfe}} {
		if bytes.Equal(magic, m) {
			return true
		}
	}
	return false
}

// readerAt returns the open file as an io.ReaderAt, or reads the whole file when it is not one.
func readerAt(fsys fs.FS, p string, file fs.File) (io.ReaderAt, error) {
	if at, ok := file.(io.ReaderAt); ok {
		return at, nil
	}
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil, fmt.Errorf("bundle: reading %s: %w", p, err)
	}
	return bytes.NewReader(data), nil
}
