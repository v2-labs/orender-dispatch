// Command orender-dispatch runs openRender frame sequences from a job bundle.
package main

import (
	"os"

	"github.com/v2-labs/orender-dispatch/internal/cli"
	"github.com/v2-labs/orender-dispatch/internal/procexec"
)

// version is the tool's version. A release build sets it with
// -ldflags "-X main.version=<v>"; it is "dev" otherwise. It is a build-time constant, read once.
var version = "dev"

func main() {
	streams := cli.Streams{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}
	deps := cli.Deps{
		Version:  version,
		Getenv:   os.Getenv,
		LookPath: procexec.LookPath,
		Stat:     cli.OSStat{},
		Runner:   procexec.NewOpenRenderRunner(os.Environ()),
	}
	os.Exit(cli.Main(os.Args, streams, deps))
}
