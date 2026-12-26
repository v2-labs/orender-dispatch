package rib

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"
)

func gzipBytes(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gunzipBytes(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("output is not gzip: %v", err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(plain)
}

func TestRewriteWithNoChangeIsByteIdentical(t *testing.T) {
	visited := 0
	fn := func(Statement, Token) (string, bool) { visited++; return "", false }
	t.Run("plain", func(t *testing.T) {
		var out bytes.Buffer
		changes, err := Rewrite(strings.NewReader(sampleRIB), &out, fn)
		if err != nil {
			t.Fatal(err)
		}
		if out.Len() == 0 || out.String() != sampleRIB {
			t.Fatalf("output differs from input:\n%q", out.String())
		}
		if len(changes) != 0 {
			t.Fatalf("changes = %+v, want none", changes)
		}
	})
	t.Run("gzip", func(t *testing.T) {
		var out bytes.Buffer
		if _, err := Rewrite(bytes.NewReader(gzipBytes(t, sampleRIB)), &out, fn); err != nil {
			t.Fatal(err)
		}
		if got := gunzipBytes(t, out.Bytes()); got != sampleRIB {
			t.Fatalf("decompressed output differs:\n%q", got)
		}
	})
	if visited == 0 {
		t.Fatal("fn was never called")
	}
}

func TestRewriteReplacesOnlyThatToken(t *testing.T) {
	var seen []string
	fn := func(st Statement, tok Token) (string, bool) {
		seen = append(seen, st.Name+":"+tok.Text)
		if st.Name == "ReadArchive" {
			return "scene/archives/other.rib", true
		}
		return "", false
	}
	var out bytes.Buffer
	changes, err := Rewrite(strings.NewReader(sampleRIB), &out, fn)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(sampleRIB, `"scene/archives/set.rib"`, `"scene/archives/other.rib"`, 1)
	if out.String() != want {
		t.Fatalf("output:\n%q\nwant:\n%q", out.String(), want)
	}
	if len(changes) != 1 || changes[0] != (Change{Line: 7, Old: "scene/archives/set.rib", New: "scene/archives/other.rib"}) {
		t.Fatalf("changes = %+v", changes)
	}
	if len(seen) == 0 || !strings.Contains(strings.Join(seen, " "), "Display:output/frame.0012.png") {
		t.Fatalf("fn saw %v", seen)
	}
	for _, s := range seen {
		if strings.HasPrefix(s, "FrameBegin") {
			t.Errorf("fn was called for a non-string token: %s", s)
		}
	}
}

func TestRewriteKeepsEscapesValid(t *testing.T) {
	fn := func(st Statement, tok Token) (string, bool) {
		if st.Name == "ReadArchive" {
			return "a \"quoted\" \\ name\nnext", true
		}
		return "", false
	}
	var out bytes.Buffer
	if _, err := Rewrite(strings.NewReader(sampleRIB), &out, fn); err != nil {
		t.Fatal(err)
	}
	statements, err := Scan(&out)
	if err != nil {
		t.Fatalf("the rewritten file does not scan: %v", err)
	}
	found := false
	for _, st := range statements {
		if st.Name == "ReadArchive" {
			found = true
			if got := st.Tokens[0].Text; got != "a \"quoted\" \\ name\nnext" {
				t.Errorf("the replacement reads back as %q", got)
			}
		}
	}
	if !found {
		t.Fatal("ReadArchive vanished")
	}
}

func TestRewriteGzipStaysGzip(t *testing.T) {
	fn := func(st Statement, tok Token) (string, bool) {
		if st.Name == "Display" && tok.Text == "file" {
			return "tiff", true
		}
		return "", false
	}
	var out bytes.Buffer
	changes, err := Rewrite(bytes.NewReader(gzipBytes(t, sampleRIB)), &out, fn)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := gunzipBytes(t, out.Bytes()), strings.Replace(sampleRIB, `"file"`, `"tiff"`, 1); got != want {
		t.Fatalf("decompressed output:\n%q\nwant:\n%q", got, want)
	}
	if len(changes) != 1 || changes[0].Line != 5 {
		t.Fatalf("changes = %+v", changes)
	}
}

func TestRewriteRejectsBadInput(t *testing.T) {
	var out bytes.Buffer
	_, err := Rewrite(strings.NewReader("Display \"abc\n"), &out, func(Statement, Token) (string, bool) { return "", false })
	if err == nil {
		t.Fatal("an unterminated string must fail the rewrite")
	}
}
