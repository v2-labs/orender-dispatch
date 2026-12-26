package framerange

import (
	"fmt"
	"strconv"
	"strings"
)

// ToOrender converts one OpenJD range element into the form that orender -f accepts:
// n becomes n, a-b becomes a:b and a-b:s becomes a:s:b. It rejects what orender has no form
// for: an empty string, a non-integer, a comma list, a zero or negative step and a start
// above the end. It is the one conversion the launcher uses.
func ToOrender(expr string) (string, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", fmt.Errorf("%w: orender -f needs a frame or a range", ErrEmpty)
	}
	if strings.Contains(expr, ",") {
		return "", fmt.Errorf("framerange: %q is a comma list; orender -f takes one frame or one range", expr)
	}
	parsed, err := parseElement(expr)
	if err != nil {
		return "", err
	}
	if !parsed.isRange {
		return strconv.Itoa(parsed.first), nil
	}
	hasStep := strings.Contains(expr, ":")
	if hasStep && parsed.step <= 0 {
		return "", fmt.Errorf("framerange: %q: the step must be positive", expr)
	}
	if parsed.first > parsed.last {
		return "", fmt.Errorf("framerange: %q: the start is greater than the end", expr)
	}
	if !hasStep {
		return fmt.Sprintf("%d:%d", parsed.first, parsed.last), nil
	}
	return fmt.Sprintf("%d:%d:%d", parsed.first, parsed.step, parsed.last), nil
}
