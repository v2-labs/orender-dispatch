package launcher

// The exit codes of `orender-dispatch launch` (contracts/launcher.md, "Exit codes"). Codes 20 to
// 27 lie outside 1, 2, 126, 127 and 128 + n, so a farm never confuses them with a shell's or a
// signal's.
const (
	ExitOK            = 0
	ExitUsage         = 2
	ExitConfig        = 3
	ExitNotFound      = 20
	ExitExit1         = 21
	ExitExit255       = 22
	ExitExitOther     = 23
	ExitSignal        = 24
	ExitMissingOutput = 25
	ExitEmptyOutput   = 26
	ExitCancelled     = 27
)
