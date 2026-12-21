package cli

// The exit codes of every subcommand except launch (contracts/cli.md, "Exit codes").
const (
	// ExitOK is success.
	ExitOK = 0
	// ExitInternal is an internal or I/O error not covered by another code.
	ExitInternal = 1
	// ExitUsage is a usage error: an unknown subcommand or option, a bad value, an option after
	// an operand.
	ExitUsage = 2
	// ExitInvalid is an invalid bundle or template: verification or validation failed.
	ExitInvalid = 3
	// ExitFailedRun is a run in which at least one task failed permanently.
	ExitFailedRun = 4
	// ExitCancelled is a run the user interrupted with SIGINT or SIGTERM.
	ExitCancelled = 5
	// ExitRefused is a bundle that uses RunProgram or DynamicLoad, or carries flagged native
	// code, without permission, or a resume that refused a foreign run directory.
	ExitRefused = 6
	// ExitEnvironment is an openRender install that was not found, a run directory that cannot
	// be written, or a bundle collect with no openRender version.
	ExitEnvironment = 7
)
