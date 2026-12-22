package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
)

// templateCommand is the template group: validate.
func templateCommand() command {
	return command{
		name:    "template",
		summary: "Validate job templates",
		sub:     []command{templateValidateCommand()},
	}
}

func templateValidateCommand() command {
	var asJSON bool
	return command{
		name:    "validate",
		summary: "Check a job template against the supported OpenJD subset and the job-model rules",
		usage:   "[--json] <template.json>",
		define: func(fs *flag.FlagSet) {
			fs.BoolVar(&asJSON, "json", false, "print one JSON object instead of text")
		},
		minOperands: 1,
		maxOperands: 1,
		run: func(inv invocation) int {
			data, err := os.ReadFile(inv.operands[0])
			if err != nil {
				fmt.Fprintf(inv.streams.Err, "%s template validate: %v\n", programName, err)
				return ExitInvalid
			}
			problems := checkTemplate(data)
			var out []byte
			if asJSON {
				if out, err = templateJSON(problems); err != nil {
					fmt.Fprintf(inv.streams.Err, "%s template validate: %v\n", programName, err)
					return ExitInternal
				}
			} else {
				out = []byte(templateText(problems))
			}
			if code := write(inv, "template validate", out); code != ExitOK {
				return code
			}
			if len(problems) > 0 {
				return ExitInvalid
			}
			return ExitOK
		},
	}
}

// checkTemplate decodes and validates a template and returns every problem it has: the one
// decode error, or each violation of the job-model rules.
func checkTemplate(data []byte) []jobmodel.ValidationError {
	job, err := jobmodel.Decode(data)
	if err != nil {
		return []jobmodel.ValidationError{jobmodel.DecodeViolation(err)}
	}
	return jobmodel.Violations(jobmodel.Validate(job))
}

// templateText is "ok" for a valid template, else one line for each problem: the JSON path, the
// message and the rule. A problem with the document as a whole has no path and says "template".
func templateText(problems []jobmodel.ValidationError) string {
	if len(problems) == 0 {
		return "ok\n"
	}
	var b strings.Builder
	for _, p := range problems {
		path := p.Path
		if path == "" {
			path = "template"
		}
		fmt.Fprintf(&b, "%s: %s (rule %s)\n", path, p.Message, p.Rule)
	}
	return b.String()
}

// templateJSON is the one-line JSON object of template validate: whether the template is valid
// and the list of its problems, empty when there are none.
func templateJSON(problems []jobmodel.ValidationError) ([]byte, error) {
	type problem struct {
		Path    string `json:"path"`
		Rule    string `json:"rule"`
		Message string `json:"message"`
	}
	list := make([]problem, 0, len(problems))
	for _, p := range problems {
		list = append(list, problem{p.Path, p.Rule, p.Message})
	}
	// The messages hold < and >, which are written as they are.
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(struct {
		Valid  bool      `json:"valid"`
		Errors []problem `json:"errors"`
	}{len(problems) == 0, list})
	return out.Bytes(), err
}
