package progress

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTheStartedRunEventAlwaysSaysWhetherItResumed(t *testing.T) {
	for _, resumed := range []bool{false, true} {
		data, err := json.Marshal(&RunEvent{State: StateStarted, Bundle: "/b", Resumed: resumed, Processes: 2, Threads: 2, TasksTotal: 3})
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		v, ok := got["resumed"]
		if !ok || v != resumed {
			t.Errorf("started with Resumed %v: resumed = %v (present %v) in %s", resumed, v, ok, data)
		}
		for _, key := range []string{"bundle", "processes", "threads", "tasks_total", "state"} {
			if _, ok := got[key]; !ok {
				t.Errorf("the started event lost %q: %s", key, data)
			}
		}
	}
}

func TestOnlyTheStartedRunEventCarriesResumed(t *testing.T) {
	ms, code := int64(5), 0
	data, err := json.Marshal(&RunEvent{State: StateSucceeded, Counts: &Counts{Succeeded: 1}, DurationMS: &ms, ExitCode: &code})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "resumed") {
		t.Errorf("the end of a run says whether it resumed: %s", data)
	}
	for _, want := range []string{`"counts"`, `"duration_ms":5`, `"exit_code":0`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the end of a run lacks %s: %s", want, data)
		}
	}
}
