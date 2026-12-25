package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"runtime"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// defaultVersion is the tool's version when the build sets none (P-26).
const defaultVersion = "dev"

// versionInfo is what the version command prints; it is the object of version --json.
type versionInfo struct {
	Version               string `json:"version"`
	GoVersion             string `json:"go_version"`
	Target                string `json:"target"`
	ProgressSchemaVersion string `json:"progress_schema_version"`
}

func versionCommand(deps Deps) command {
	var asJSON bool
	info := versionInfo{
		Version:               deps.Version,
		GoVersion:             runtime.Version(),
		Target:                runtime.GOOS + "/" + runtime.GOARCH,
		ProgressSchemaVersion: progress.SchemaVersion,
	}
	if info.Version == "" {
		info.Version = defaultVersion
	}
	return command{
		name:    "version",
		summary: "print the tool's version",
		usage:   "[--json]",
		define: func(fs *flag.FlagSet) {
			fs.BoolVar(&asJSON, "json", false, "print one JSON object instead of text")
		},
		maxOperands: 0,
		run: func(inv invocation) int {
			if asJSON {
				encoder := json.NewEncoder(inv.streams.Out)
				encoder.SetEscapeHTML(false) // < > & as they are, like every --json output of the tool
				if err := encoder.Encode(info); err != nil {
					fmt.Fprintf(inv.streams.Err, "%s version: %v\n", programName, err)
					return ExitInternal
				}
				return ExitOK
			}
			fmt.Fprintf(inv.streams.Out, "%s %s\nbuilt with %s\ntarget %s\nprogress schema %s\n",
				programName, info.Version, info.GoVersion, info.Target, info.ProgressSchemaVersion)
			return ExitOK
		},
	}
}

// commands is the command table of the tool. A new subcommand is one more entry.
func commands(deps Deps) []command {
	return []command{versionCommand(deps), bundleCommand(deps), templateCommand(), launchCommand(deps), runCommand(deps), resumeCommand(deps), statusCommand(), schemaCommand()}
}
