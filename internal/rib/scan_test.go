package rib

import (
	"bytes"
	"compress/gzip"
	"slices"
	"strings"
	"testing"
)

const sampleRIB = `##RenderMan RIB
version 3.04
# a comment with "quotes" and FrameEnd in it
FrameBegin 12
Display "output/frame.0012.png" "file" "rgba"
Option "searchpath" "texture" ["a:b" "c"]
ReadArchive "scene/archives/set.rib"
Procedural "RunProgram" ["gen.py" "-n 3"] [-1 1 -1 1 -1.5e0 +1]
MakeTexture "in.png" "out.tex" "periodic" "periodic" "box" 1 1 "string foo" ["bar \"q\""]
Surface "matte" "string texturename" "wood.tex"
FrameEnd
`

func scanString(t *testing.T, text string) []Statement {
	t.Helper()
	got, err := Scan(strings.NewReader(text))
	if err != nil {
		t.Fatalf("Scan error: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("Scan read no statement")
	}
	return got
}

func TestScanStatements(t *testing.T) {
	got := scanString(t, sampleRIB)
	type want struct {
		name    string
		line    int
		strings []string
	}
	wants := []want{
		{"version", 2, nil},
		{"FrameBegin", 4, nil},
		{"Display", 5, []string{"output/frame.0012.png", "file", "rgba"}},
		{"Option", 6, []string{"searchpath", "texture", "a:b", "c"}},
		{"ReadArchive", 7, []string{"scene/archives/set.rib"}},
		{"Procedural", 8, []string{"RunProgram", "gen.py", "-n 3"}},
		{"MakeTexture", 9, []string{"in.png", "out.tex", "periodic", "periodic", "box", "string foo", `bar "q"`}},
		{"Surface", 10, []string{"matte", "string texturename", "wood.tex"}},
		{"FrameEnd", 11, nil},
	}
	if len(got) != len(wants) {
		t.Fatalf("read %d statements, want %d: %+v", len(got), len(wants), got)
	}
	for i, w := range wants {
		st := got[i]
		if st.Name != w.name || st.Line != w.line {
			t.Errorf("statement %d = %s line %d, want %s line %d", i, st.Name, st.Line, w.name, w.line)
		}
		var texts []string
		for _, tok := range st.Tokens {
			if tok.Kind == String {
				texts = append(texts, tok.Text)
			}
		}
		if strings.Join(texts, "|") != strings.Join(w.strings, "|") {
			t.Errorf("statement %s strings = %q, want %q", w.name, texts, w.strings)
		}
	}
}

func TestScanTokenKindsAndSpans(t *testing.T) {
	got := scanString(t, sampleRIB)
	var procedural Statement
	for _, st := range got {
		if st.Name == "Procedural" {
			procedural = st
		}
	}
	kinds := []TokenKind{String, OpenBracket, String, String, CloseBracket, OpenBracket, CloseBracket}
	if len(procedural.Tokens) != len(kinds) {
		t.Fatalf("Procedural has %d tokens, want %d: %+v", len(procedural.Tokens), len(kinds), procedural.Tokens)
	}
	for i, kind := range kinds {
		if procedural.Tokens[i].Kind != kind {
			t.Errorf("token %d kind = %d, want %d", i, procedural.Tokens[i].Kind, kind)
		}
	}
	checked := 0
	for _, st := range got {
		for _, tok := range st.Tokens {
			if tok.Kind != String {
				continue
			}
			raw := sampleRIB[tok.Start:tok.End]
			if !strings.HasPrefix(raw, `"`) || !strings.HasSuffix(raw, `"`) {
				t.Errorf("span of %q is %q: not a quoted token", tok.Text, raw)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no string span was checked")
	}
	for _, st := range got {
		if st.Name != "MakeTexture" {
			continue
		}
		last := st.Tokens[len(st.Tokens)-2]
		if raw := sampleRIB[last.Start:last.End]; raw != `"bar \"q\""` {
			t.Errorf("escaped string span = %q", raw)
		}
	}
}

// The numbers of an array are checked but not returned: a mesh has millions of them, and
// nothing reads them. The allocation bound is what keeps a large scene from filling the memory.
func TestScanKeepsNoArrayNumbers(t *testing.T) {
	const numbers = 100_000
	text := []byte("FrameBegin 7\nPoints \"P\" [" + strings.Repeat("0.123456 ", numbers) + "] \"constantwidth\" 2\n")
	got, err := scanText(text)
	if err != nil || len(got) != 2 {
		t.Fatalf("scanText = %d statements, error %v, want 2", len(got), err)
	}
	if frame := got[0].Tokens; len(frame) != 1 || frame[0].Text != "7" {
		t.Errorf("FrameBegin tokens = %+v, want the number 7", frame)
	}
	var kinds []TokenKind
	for _, tok := range got[1].Tokens {
		kinds = append(kinds, tok.Kind)
	}
	if want := []TokenKind{String, OpenBracket, CloseBracket, String, Number}; !slices.Equal(kinds, want) {
		t.Errorf("Points has %d tokens, want the kinds %v", len(kinds), want)
	}
	allocs := testing.AllocsPerRun(1, func() {
		if _, err := scanText(text); err != nil {
			t.Error(err)
		}
	})
	if allocs > 100 {
		t.Errorf("scanning %d array numbers made %.0f allocations, want at most 100", numbers, allocs)
	}
}

func TestScanRejectsABadArrayNumber(t *testing.T) {
	_, err := Scan(strings.NewReader("Points \"P\" [1 2\n1.2.3]\n"))
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("error = %v, want one that names line 2", err)
	}
}

func TestScanDecodesEscapes(t *testing.T) {
	text := `Display "a\\b\tc\101\n" "d"` + "\n"
	got := scanString(t, text)
	if want := "a\\b\tcA\n"; got[0].Tokens[0].Text != want {
		t.Fatalf("decoded %q, want %q", got[0].Tokens[0].Text, want)
	}
}

func TestScanAcceptsNonASCIIInStrings(t *testing.T) {
	got := scanString(t, "ReadArchive \"scene/caf\u00e9.rib\"\n")
	if got[0].Tokens[0].Text != "scene/caf\u00e9.rib" {
		t.Fatalf("text = %q", got[0].Tokens[0].Text)
	}
}

func TestScanGzip(t *testing.T) {
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	if _, err := zw.Write([]byte(sampleRIB)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	plain := scanString(t, sampleRIB)
	got, err := Scan(&packed)
	if err != nil {
		t.Fatalf("Scan(gzip) error: %v", err)
	}
	if len(got) != len(plain) {
		t.Fatalf("gzip read %d statements, plain %d", len(got), len(plain))
	}
	for i := range plain {
		if got[i].Name != plain[i].Name || got[i].Line != plain[i].Line || len(got[i].Tokens) != len(plain[i].Tokens) {
			t.Errorf("statement %d differs: %+v vs %+v", i, got[i], plain[i])
		}
	}
}

func TestScanRejects(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		reason string
	}{
		{"binary RIB", "FrameBegin 1\n\x80\x01\x02", "binary"},
		{"binary RIB marker bytes", "\x89\x53\x54", "binary"},
		{"unterminated string", "Display \"abc\n", "unterminated"},
		{"stray character", "FrameBegin {1}\n", "unexpected"},
		{"argument before any request", "1 2 3\nFrameBegin\n", "before"},
		{"bad gzip", "\x1f\x8b\x08 not really", "gzip"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Scan(strings.NewReader(tc.text))
			if err == nil {
				t.Fatalf("Scan = %+v, want an error", got)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Errorf("error %q does not contain %q", err, tc.reason)
			}
		})
	}
}

func TestScanBinaryErrorNamesTheOffset(t *testing.T) {
	_, err := Scan(strings.NewReader("FrameBegin 1\n\x80\x01"))
	if err == nil || !strings.Contains(err.Error(), "offset 13") {
		t.Fatalf("error = %v, want one that names offset 13", err)
	}
}
