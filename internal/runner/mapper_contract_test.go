package runner

import (
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// TestTheIdentityMapperMeetsThePathMapperContract runs the shared suite (T145) against the
// mapper a run has without --path-mapping: it maps nothing, so every input is unmatched.
func TestTheIdentityMapperMeetsThePathMapperContract(t *testing.T) {
	teststub.MapperContract(t, func(*testing.T) teststub.Mapper { return identityMapper{} },
		[]string{"/Volumes/render/job", "/", "/a b/é", "relative/x"})
}

// TestARunWithoutRulesHasTheIdentityMapper pins what the default is.
func TestARunWithoutRulesHasTheIdentityMapper(t *testing.T) {
	if _, ok := NewRulesMapper(nil).(identityMapper); !ok {
		t.Errorf("NewRulesMapper(nil) = %T, want the identity mapper", NewRulesMapper(nil))
	}
}
