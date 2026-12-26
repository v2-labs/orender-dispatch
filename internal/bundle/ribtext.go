package bundle

import (
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/rib"
)

// maxStatementText bounds the text a report quotes for one statement.
const maxStatementText = 160

// statementText quotes a statement for a report: its name and its arguments, cut short when it
// is long. The numbers inside arrays are not kept by the scanner, so an array shows only its
// strings.
func statementText(st rib.Statement) string {
	var b strings.Builder
	b.WriteString(st.Name)
	for _, token := range st.Tokens {
		b.WriteByte(' ')
		switch token.Kind {
		case rib.String:
			b.WriteString(rib.Quote(token.Text))
		default:
			b.WriteString(token.Text)
		}
		if b.Len() > maxStatementText {
			return strings.TrimRight(b.String()[:maxStatementText], " ") + "..."
		}
	}
	return b.String()
}

// stringArguments returns the string tokens of a statement that are not inside an array, in
// order: the positional strings and the names of a parameter list.
func stringArguments(st rib.Statement) []rib.Token {
	var out []rib.Token
	depth := 0
	for _, token := range st.Tokens {
		switch token.Kind {
		case rib.OpenBracket:
			depth++
		case rib.CloseBracket:
			depth = max(depth-1, 0)
		case rib.String:
			if depth == 0 {
				out = append(out, token)
			}
		}
	}
	return out
}
