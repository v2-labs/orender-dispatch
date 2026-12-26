package bundle

import (
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

// emptyDigest is the SHA-256 of no bytes.
const emptyDigest = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// recordingFS wraps an in-memory file system and records every path opened.
type recordingFS struct {
	files  fstest.MapFS
	mu     sync.Mutex
	opened []string
}

func (r *recordingFS) Open(name string) (fs.File, error) {
	r.mu.Lock()
	r.opened = append(r.opened, name)
	r.mu.Unlock()
	return r.files.Open(name)
}

func newRecordingFS(files map[string]string) *recordingFS {
	m := fstest.MapFS{}
	for name, content := range files {
		m[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return &recordingFS{files: m}
}

func TestScanFilesListsEveryFileOutsideTheIgnoredDirectories(t *testing.T) {
	fsys := newRecordingFS(map[string]string{
		"template.json":          "abc",
		"scene/b.rib":            "abc",
		"scene/a.rib":            "",
		"scene/output/keep.txt":  "abc", // output/ is ignored only at the root
		"textures/wood.tex":      "abc",
		"output/frame.0001.tif":  "abc",
		"generated/shaders/x.so": "abc",
		"run/state.json":         "abc",
	})
	got, err := ScanFiles(fsys)
	if err != nil {
		t.Fatalf("ScanFiles: %v", err)
	}
	want := []FileEntry{
		{Path: "scene/a.rib", Size: 0, SHA256: emptyDigest},
		{Path: "scene/b.rib", Size: 3, SHA256: hashA},
		{Path: "scene/output/keep.txt", Size: 3, SHA256: hashA},
		{Path: "template.json", Size: 3, SHA256: hashA},
		{Path: "textures/wood.tex", Size: 3, SHA256: hashA},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ScanFiles =\n%+v\nwant\n%+v", got, want)
	}
	if len(fsys.opened) == 0 {
		t.Fatal("the scan opened nothing")
	}
	for _, name := range fsys.opened {
		for _, ignored := range []string{"output", "generated", "run"} {
			if name == ignored || strings.HasPrefix(name, ignored+"/") {
				t.Errorf("the scan opened %q, which lies under the ignored directory %s/", name, ignored)
			}
		}
	}
}

func TestScanFilesOfAnEmptyBundleIsEmpty(t *testing.T) {
	got, err := ScanFiles(newRecordingFS(map[string]string{"output/a.tif": "abc"}))
	if err != nil {
		t.Fatalf("ScanFiles: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("ScanFiles = %+v, want no file", got)
	}
}

// countingReader serves n zero bytes and records the largest read it was asked for. It has no
// WriteTo, so a copy must go through Read.
type countingReader struct {
	remaining int64
	largest   int
	reads     int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.reads++
	c.largest = max(c.largest, len(p))
	if c.remaining == 0 {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), c.remaining))
	clear(p[:n])
	c.remaining -= int64(n)
	return n, nil
}

func TestHashReaderReadsInBoundedChunks(t *testing.T) {
	const total = 16 << 20
	reader := &countingReader{remaining: total}
	size, digest, err := hashReader(reader)
	if err != nil {
		t.Fatalf("hashReader: %v", err)
	}
	if size != total {
		t.Fatalf("size = %d, want %d", size, total)
	}
	if reader.reads == 0 {
		t.Fatal("hashReader read nothing")
	}
	if reader.largest > 1<<20 {
		t.Fatalf("hashReader asked for %d bytes at once, want at most 1 MiB", reader.largest)
	}
	expected := sha256.New()
	block := make([]byte, 4096)
	for range total / len(block) {
		expected.Write(block)
	}
	if want := hexOf(expected.Sum(nil)); digest != want {
		t.Fatalf("digest = %s, want %s", digest, want)
	}
}

func TestHashReaderPassesOnAReadError(t *testing.T) {
	boom := errors.New("disk on fire")
	_, _, err := hashReader(io.MultiReader(strings.NewReader("abc"), errReader{boom}))
	if !errors.Is(err, boom) {
		t.Fatalf("hashReader error = %v, want the reader's", err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}
