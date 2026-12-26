package runner

import (
	"errors"
	"testing"
	"time"
)

func TestDefaultsFollowTheCoreCount(t *testing.T) {
	tests := []struct {
		name         string
		in           OptionsInput
		wantP, wantT int
	}{
		{"8 cores give 4 processes of 2 threads", OptionsInput{Cores: 8}, 4, 2},
		{"3 cores give 1 process of 2 threads", OptionsInput{Cores: 3}, 1, 2},
		{"2 cores give 1 process of 2 threads", OptionsInput{Cores: 2}, 1, 2},
		{"1 core degrades to 1 process of 1 thread with no error", OptionsInput{Cores: 1}, 1, 1},
		{"ThreadsPerTask of the file is the default thread count", OptionsInput{Cores: 8, ThreadsPerTask: 4}, 2, 4},
		{"a default thread count above the cores degrades to the cores", OptionsInput{Cores: 2, ThreadsPerTask: 4}, 1, 2},
		{"--threads wins over ThreadsPerTask", OptionsInput{Cores: 8, ThreadsPerTask: 4, Threads: 1}, 8, 1},
		{"--threads 3 on 8 cores leaves room for 2 processes", OptionsInput{Cores: 8, Threads: 3}, 2, 3},
		{"both given and within the cores", OptionsInput{Cores: 8, Processes: 4, Threads: 2}, 4, 2},
		{"--processes alone keeps the default threads", OptionsInput{Cores: 8, Processes: 2}, 2, 2},
	}
	if len(tests) == 0 {
		t.Fatal("no cases")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveOptions(tc.in)
			if err != nil {
				t.Fatalf("ResolveOptions: %v", err)
			}
			if got.Processes != tc.wantP || got.Threads != tc.wantT || got.Oversubscribed {
				t.Errorf("got P=%d T=%d oversubscribed=%v, want P=%d T=%d", got.Processes, got.Threads, got.Oversubscribed, tc.wantP, tc.wantT)
			}
		})
	}
}

func TestSuppliedValuesBeyondTheCoresAreAUsageErrorUnlessOversubscribed(t *testing.T) {
	tests := []struct {
		name        string
		in          OptionsInput
		wantErr     bool
		wantP       int
		wantT       int
		wantWarning bool
	}{
		{"4 x 4 on 8 cores", OptionsInput{Cores: 8, Processes: 4, Threads: 4}, true, 0, 0, false},
		{"the same with --oversubscribe", OptionsInput{Cores: 8, Processes: 4, Threads: 4, Oversubscribe: true}, false, 4, 4, true},
		{"--threads above the cores", OptionsInput{Cores: 2, Threads: 4}, true, 0, 0, false},
		{"--processes with the default threads", OptionsInput{Cores: 4, Processes: 3}, true, 0, 0, false},
		{"--oversubscribe with values inside the cores warns of nothing", OptionsInput{Cores: 8, Processes: 2, Threads: 2, Oversubscribe: true}, false, 2, 2, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveOptions(tc.in)
			if tc.wantErr {
				if !errors.Is(err, ErrUsage) {
					t.Fatalf("ResolveOptions = %+v, %v, want a usage error", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveOptions: %v", err)
			}
			if got.Processes != tc.wantP || got.Threads != tc.wantT || got.Oversubscribed != tc.wantWarning {
				t.Errorf("got P=%d T=%d oversubscribed=%v, want P=%d T=%d oversubscribed=%v", got.Processes, got.Threads, got.Oversubscribed, tc.wantP, tc.wantT, tc.wantWarning)
			}
		})
	}
}

func TestOptionBounds(t *testing.T) {
	tests := []struct {
		name    string
		in      OptionsInput
		wantErr bool
		timeout time.Duration
		grace   time.Duration
	}{
		{"no timeout and no grace", OptionsInput{Cores: 8}, false, 0, 0},
		{"a timeout", OptionsInput{Cores: 8, Timeout: 45 * time.Minute}, false, 45 * time.Minute, 0},
		{"a negative timeout", OptionsInput{Cores: 8, Timeout: -time.Second}, true, 0, 0},
		{"the smallest grace", OptionsInput{Cores: 8, Grace: time.Second}, false, 0, time.Second},
		{"the largest grace", OptionsInput{Cores: 8, Grace: 600 * time.Second}, false, 0, 600 * time.Second},
		{"a grace below one second", OptionsInput{Cores: 8, Grace: 500 * time.Millisecond}, true, 0, 0},
		{"a grace above 600 seconds", OptionsInput{Cores: 8, Grace: 601 * time.Second}, true, 0, 0},
		{"a negative process count", OptionsInput{Cores: 8, Processes: -1}, true, 0, 0},
		{"a negative thread count", OptionsInput{Cores: 8, Threads: -2}, true, 0, 0},
		{"no cores known", OptionsInput{}, true, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveOptions(tc.in)
			if tc.wantErr {
				if !errors.Is(err, ErrUsage) {
					t.Fatalf("ResolveOptions = %+v, %v, want a usage error", got, err)
				}
				return
			}
			if err != nil || got.Timeout != tc.timeout || got.Grace != tc.grace {
				t.Errorf("got %+v, %v, want timeout %v grace %v", got, err, tc.timeout, tc.grace)
			}
		})
	}
}

func TestAThreadCountFromParamIsUserSuppliedLikeThreads(t *testing.T) {
	tests := []struct {
		name         string
		in           OptionsInput
		wantErr      bool
		wantP, wantT int
		wantWarning  bool
	}{
		{"--param ThreadsPerTask above the cores", OptionsInput{Cores: 4, ParamThreads: 8}, true, 0, 0, false},
		{"the same with --oversubscribe", OptionsInput{Cores: 4, ParamThreads: 8, Oversubscribe: true}, false, 1, 8, true},
		{"--param ThreadsPerTask within the cores", OptionsInput{Cores: 8, ParamThreads: 4}, false, 2, 4, false},
		{"--threads wins over --param, and both are user-supplied", OptionsInput{Cores: 4, Threads: 2, ParamThreads: 8}, false, 2, 2, false},
		{"--threads above the cores wins over a small --param", OptionsInput{Cores: 4, Threads: 8, ParamThreads: 1}, true, 0, 0, false},
		{"--param wins over the bundle's own value", OptionsInput{Cores: 8, ParamThreads: 1, ThreadsPerTask: 4}, false, 8, 1, false},
		{"the bundle's own value above the cores is a default and degrades", OptionsInput{Cores: 4, ThreadsPerTask: 8}, false, 1, 4, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveOptions(tc.in)
			if tc.wantErr {
				if !errors.Is(err, ErrUsage) {
					t.Fatalf("ResolveOptions = %+v, %v, want a usage error", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveOptions: %v", err)
			}
			if got.Processes != tc.wantP || got.Threads != tc.wantT || got.Oversubscribed != tc.wantWarning {
				t.Errorf("got P=%d T=%d oversubscribed=%v, want P=%d T=%d oversubscribed=%v", got.Processes, got.Threads, got.Oversubscribed, tc.wantP, tc.wantT, tc.wantWarning)
			}
		})
	}
}
