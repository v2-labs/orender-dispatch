package cli

import (
	"flag"
	"fmt"
	"strings"
)

// groupUsage describes the commands of a table.
func groupUsage(path []string, table []command) string {
	var b strings.Builder
	name := strings.Join(path, " ")
	fmt.Fprintf(&b, "Usage: %s <command> [options] [operands]\n\nCommands:\n", name)
	width := 0
	for _, c := range table {
		width = max(width, len(c.name))
	}
	for _, c := range table {
		fmt.Fprintf(&b, "  %-*s  %s\n", width, c.name, c.summary)
	}
	fmt.Fprintf(&b, "\nUse '%s <command> --help' for the usage of a command.\n", name)
	return b.String()
}

// commandUsage describes a leaf command and its options.
func commandUsage(path []string, c command, fs *flag.FlagSet) string {
	var b strings.Builder
	line := strings.Join(path, " ")
	if c.usage != "" {
		line += " " + c.usage
	}
	fmt.Fprintf(&b, "Usage: %s\n\n%s\n", line, c.summary)
	var options strings.Builder
	fs.VisitAll(func(f *flag.Flag) {
		form := "--" + f.Name
		if !isBool(f) {
			form += " <value>"
		}
		fmt.Fprintf(&options, "  %s\n      %s", form, f.Usage)
		if f.DefValue != "" && f.DefValue != "false" {
			fmt.Fprintf(&options, " (default %s)", f.DefValue)
		}
		options.WriteString("\n")
	})
	if options.Len() > 0 {
		b.WriteString("\nOptions:\n" + options.String())
	}
	return b.String()
}
