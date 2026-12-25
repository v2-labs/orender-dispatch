package jobmodel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The limits of environments and host requirements. The OpenJD references are to
// "2023-09-Template-Schemas", the specification of the template schema.
const (
	maxEnvironmentNameLength = 64   // section 4, <EnvironmentName>
	maxVariableNameLength    = 256  // section 4, <EnvironmentVariableName>
	maxVariableValueLength   = 2048 // section 4, <EnvironmentVariableValue>
	maxHostRequirements      = 50   // section 3.3, <HostRequirements>
	maxCapabilityNameLength  = 100  // section 3.3, <AmountCapabilityName>, <AttributeCapabilityName>
	maxAttributeValues       = 50   // section 3.3, <AttributeRequirement> anyOf and allOf
	maxAttributeValueLength  = 100  // section 3.3, <AttributeCapabilityValue>
)

var (
	// Section 4: a variable name is an identifier of 1 to 256 characters.
	variableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// Section 3.3: [<Identifier>:]amount.<Identifier>[.<Identifier>]*, and attr likewise. The
	// vendor prefix is an identifier too.
	amountNamePattern    = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_]*:)?amount(?:\.[A-Za-z_][A-Za-z0-9_]*)+$`)
	attributeNamePattern = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_]*:)?attr(?:\.[A-Za-z_][A-Za-z0-9_]*)+$`)
	// Section 3.3: an attribute value starts with a letter or an underscore and holds letters,
	// digits, underscores and hyphens.
	attributeValuePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
)

// builtinSingleValueAttributes are the attributes of section 3.3 whose allOf holds at most one
// value.
func builtinSingleValueAttributes() []string {
	return []string{"attr.worker.os.family", "attr.worker.cpu.arch"}
}

// environments checks the job and step environments farm adapters add (sections 1.1 item 7, 3
// item 5 and 4). Job environment names are unique among the job environments. Step environment
// names are unique within one step and differ from every job environment name. Different steps
// may use one step environment name.
func (v *validator) environments() {
	jobNames := map[string]bool{}
	v.environmentList("jobEnvironments", v.job.JobEnvironments, jobNames)
	for i, step := range v.job.Steps {
		scope := make(map[string]bool, len(jobNames))
		for name := range jobNames {
			scope[name] = true
		}
		v.environmentList(fmt.Sprintf("steps[%d].stepEnvironments", i), step.StepEnvironments, scope)
	}
}

// environmentList checks one list. seen holds the names already taken in the list's scope and
// gains the names of the list.
func (v *validator) environmentList(base string, environments []Environment, seen map[string]bool) {
	for i, env := range environments {
		path := fmt.Sprintf("%s[%d]", base, i)
		v.environmentName(path+".name", env.Name, seen)
		if env.Script == nil && len(env.Variables) == 0 {
			v.add(path, RuleEnvironment, "the environment %q needs a script or variables", env.Name)
		}
		names := make([]string, 0, len(env.Variables))
		for name := range env.Variables {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			if length := utf8.RuneCountInString(name); length == 0 || length > maxVariableNameLength || !variableNamePattern.MatchString(name) {
				v.add(path+".variables."+name, RuleEnvironment,
					"the variable name %q must be 1 to %d letters, digits and underscores, not starting with a digit", abbreviate(name), maxVariableNameLength)
			}
			if length := utf8.RuneCountInString(env.Variables[name]); length > maxVariableValueLength {
				v.add(path+".variables."+name, RuleEnvironment,
					"the value of %q has at most %d characters, found %d", abbreviate(name), maxVariableValueLength, length)
			}
		}
	}
}

func (v *validator) environmentName(path, name string, seen map[string]bool) {
	length := utf8.RuneCountInString(name)
	switch {
	case length == 0:
		v.add(path, RuleEnvironment, "the environment name must not be empty")
	case length > maxEnvironmentNameLength:
		v.add(path, RuleEnvironment, "the environment name has at most %d characters, found %d", maxEnvironmentNameLength, length)
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		v.add(path, RuleEnvironment, "the environment name must not contain a control character")
	case seen[name]:
		v.add(path, RuleEnvironment, "the environment %q is defined twice in its scope: a job environment name is unique among the job environments, and a step environment name is unique within its step and differs from every job environment name", name)
	}
	if length > 0 {
		seen[name] = true
	}
}

// abbreviate shortens a name for a message.
func abbreviate(name string) string {
	if utf8.RuneCountInString(name) <= 40 {
		return name
	}
	return string([]rune(name)[:40]) + "..."
}

// hostRequirements checks each step's host requirements (section 3.3): an object that is given
// defines amounts, attributes or both, with at most 50 entries together.
func (v *validator) hostRequirements() {
	for i, step := range v.job.Steps {
		hr := step.HostRequirements
		if hr == nil {
			continue
		}
		base := fmt.Sprintf("steps[%d].hostRequirements", i)
		total := len(hr.Amounts) + len(hr.Attributes)
		switch {
		case total == 0:
			v.add(base, RuleHostRequirement, "hostRequirements must define amounts, attributes or both")
		case total > maxHostRequirements:
			v.add(base, RuleHostRequirement, "at most %d amounts and attributes together, found %d", maxHostRequirements, total)
		}
		amounts := map[string]bool{}
		for j, amount := range hr.Amounts {
			v.amount(fmt.Sprintf("%s.amounts[%d]", base, j), amount, amounts)
		}
		attributes := map[string]bool{}
		for j, attribute := range hr.Attributes {
			v.attribute(fmt.Sprintf("%s.attributes[%d]", base, j), attribute, attributes)
		}
	}
}

// capabilityName checks a name against its grammar and the 100-character limit, and reports a
// name that an earlier entry of the same list already has, compared without case.
func (v *validator) capabilityName(path, kind, name string, pattern *regexp.Regexp, seen map[string]bool) {
	if length := utf8.RuneCountInString(name); length == 0 || length > maxCapabilityNameLength || !pattern.MatchString(name) {
		v.add(path, RuleHostRequirement, "the %s name %q must be [<vendor>:]%s.<name>, made of identifiers, at most %d characters",
			kind, abbreviate(name), map[string]string{"amount": "amount", "attribute": "attr"}[kind], maxCapabilityNameLength)
		return
	}
	key := strings.ToLower(name)
	if seen[key] {
		v.add(path, RuleHostRequirement, "the %s %q is defined twice, names are compared without case", kind, name)
	}
	seen[key] = true
}

// amount checks one amount requirement: min is a non-negative number, max a positive one, and
// at least one is given. A max below the min is not a violation of the schema.
func (v *validator) amount(path string, amount AmountRequirement, seen map[string]bool) {
	v.capabilityName(path+".name", "amount", amount.Name, amountNamePattern, seen)
	if amount.Min == nil && amount.Max == nil {
		v.add(path, RuleHostRequirement, "the amount %q needs a min or a max", amount.Name)
		return
	}
	if amount.Min != nil && *amount.Min < 0 {
		v.add(path+".min", RuleHostRequirement, "min must not be negative, found %g", *amount.Min)
	}
	if amount.Max != nil && *amount.Max <= 0 {
		v.add(path+".max", RuleHostRequirement, "max must be greater than 0, found %g", *amount.Max)
	}
}

// attribute checks one attribute requirement: anyOf, allOf or both, each list with 1 to 50
// values, and at most one allOf value for the built-in single-value attributes.
func (v *validator) attribute(path string, attribute AttributeRequirement, seen map[string]bool) {
	v.capabilityName(path+".name", "attribute", attribute.Name, attributeNamePattern, seen)
	if attribute.AnyOf == nil && attribute.AllOf == nil {
		v.add(path, RuleHostRequirement, "the attribute %q needs an anyOf or an allOf list", attribute.Name)
	}
	for _, list := range []struct {
		field  string
		values []string
	}{{"anyOf", attribute.AnyOf}, {"allOf", attribute.AllOf}} {
		if list.values == nil {
			continue
		}
		if len(list.values) == 0 || len(list.values) > maxAttributeValues {
			v.add(path+"."+list.field, RuleHostRequirement, "%s holds 1 to %d values, found %d", list.field, maxAttributeValues, len(list.values))
		}
		for k, value := range list.values {
			if length := utf8.RuneCountInString(value); length == 0 || length > maxAttributeValueLength || !attributeValuePattern.MatchString(value) {
				v.add(fmt.Sprintf("%s.%s[%d]", path, list.field, k), RuleHostRequirement,
					"the %s value %q must be 1 to %d letters, digits, underscores and hyphens, starting with a letter or an underscore",
					list.field, abbreviate(value), maxAttributeValueLength)
			}
		}
	}
	for _, builtin := range builtinSingleValueAttributes() {
		if strings.EqualFold(attribute.Name, builtin) && len(attribute.AllOf) > 1 {
			v.add(path+".allOf", RuleHostRequirement, "%s takes at most one allOf value, found %d", builtin, len(attribute.AllOf))
		}
	}
}
