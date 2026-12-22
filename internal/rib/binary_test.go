package rib

import (
	"errors"
	"strings"
	"testing"
)

func TestScanReportsBinaryRIBAsErrBinary(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"a byte of 0x80 or above", "FrameBegin 1\n\x80\x01\x02"},
		{"binary marker bytes", "\x89\x53\x54"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Scan(strings.NewReader(tc.input))
			if !errors.Is(err, ErrBinary) {
				t.Fatalf("Scan error = %v, want an error that wraps ErrBinary", err)
			}
		})
	}
}

func TestScanSyntaxErrorIsNotErrBinary(t *testing.T) {
	_, err := Scan(strings.NewReader("Display \"unterminated"))
	if err == nil {
		t.Fatal("Scan accepted an unterminated string")
	}
	if errors.Is(err, ErrBinary) {
		t.Fatalf("a syntax error is reported as binary RIB: %v", err)
	}
}
