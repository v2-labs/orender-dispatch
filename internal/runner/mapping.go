package runner

import (
	"strconv"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/pathmap"
	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// NewRulesMapper is the PathMapper of OpenJD path-mapping rules (US7). A nil rules maps nothing.
func NewRulesMapper(rules *pathmap.Rules) PathMapper {
	if rules == nil {
		return identityMapper{}
	}
	return rulesMapper{rules}
}

type rulesMapper struct{ rules *pathmap.Rules }

func (m rulesMapper) Map(path string) string {
	mapped, _ := m.rules.Map(path)
	return mapped
}

// windowsRuleWarning is the one warning of a run whose rules hold WINDOWS rules, which are
// accepted and never match here (P-10), or nil when it holds none.
func windowsRuleWarning(rules *pathmap.Rules) *progress.WarningEvent {
	indexes := rules.WindowsRules()
	if len(indexes) == 0 {
		return nil
	}
	list, named := make([]string, len(indexes)), make([]string, len(indexes))
	for i, n := range indexes {
		list[i] = strconv.Itoa(n)
		named[i] = "path_mapping_rules[" + list[i] + "]"
	}
	message := "WINDOWS rule " + named[0] + " never matches on this machine"
	if len(indexes) > 1 {
		message = "WINDOWS rules " + strings.Join(named, ", ") + " never match on this machine"
	}
	return &progress.WarningEvent{
		Code: progress.WarnWindowsPathIgnore, Message: message,
		Details: map[string]string{"rules": strings.Join(list, ","), "count": strconv.Itoa(len(indexes))},
	}
}
