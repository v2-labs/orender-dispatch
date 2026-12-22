package cli

import (
	"os"
	"os/signal"
	"runtime"

	"github.com/v2-labs/orender-dispatch/internal/launcher"
	"github.com/v2-labs/orender-dispatch/internal/procexec"
)

// SystemDeps are the dependencies of the real command: the operating system's environment, PATH,
// files, processes, temporary directories and signals. main uses it, and so does a test binary
// that stands in for the command, so that both start the same thing.
func SystemDeps(version string) Deps {
	self, _ := os.Executable()
	return Deps{
		Version:    version,
		Getenv:     os.Getenv,
		LookPath:   procexec.LookPath,
		Stat:       OSStat{},
		Runner:     procexec.NewOpenRenderRunner(os.Environ()),
		Executor:   launcher.NewExecutor(),
		MkdirTemp:  os.MkdirTemp,
		Environ:    os.Environ,
		Starter:    NewProcessStarter(),
		Executable: self,
		NumCPU:     runtime.NumCPU,
		Notify: func(sigs ...os.Signal) (<-chan os.Signal, func()) {
			ch := make(chan os.Signal, 4)
			signal.Notify(ch, sigs...)
			return ch, func() { signal.Stop(ch) }
		},
	}
}
