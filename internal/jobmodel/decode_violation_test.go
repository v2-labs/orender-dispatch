package jobmodel

import (
	"errors"
	"fmt"
	"testing"
)

func TestDecodeViolationTurnsADecodeErrorIntoAViolation(t *testing.T) {
	tests := []struct {
		name string
		data string
		path string
	}{
		{"an unknown field", `{"specificationVersion": "jobtemplate-2023-09", "name": "x", "bogus": 1, "steps": []}`, "bogus"},
		{"another specification version", `{"specificationVersion": "jobtemplate-2024-01", "name": "x", "steps": []}`, "specificationVersion"},
		{"not JSON", `not json`, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(tc.data))
			if err == nil {
				t.Fatal("Decode returned no error")
			}
			got := DecodeViolation(err)
			if got.Rule != "decode" || got.Path != tc.path || got.Message == "" {
				t.Fatalf("DecodeViolation = %+v, want rule decode, path %q and a message", got, tc.path)
			}
			if wrapped := DecodeViolation(fmt.Errorf("reading: %w", err)); wrapped != got {
				t.Fatalf("a wrapped error gave %+v, want %+v", wrapped, got)
			}
		})
	}
}

func TestDecodeViolationOfAnotherError(t *testing.T) {
	got := DecodeViolation(errors.New("disk on fire"))
	if got.Rule != "decode" || got.Path != "" || got.Message != "disk on fire" {
		t.Fatalf("DecodeViolation = %+v", got)
	}
}
