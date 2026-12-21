package framerange

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// maxExpandedFrames bounds the memory that one expression can ask for. OpenJD sets no limit,
// but a range such as 1-2000000000 would otherwise exhaust memory before it is rejected.
const maxExpandedFrames = 1 << 24

// elementPattern is one element of an IntRangeExpr: n, a-b or a-b:s. The integers may be negative.
var elementPattern = regexp.MustCompile(`^(-?[0-9]+)(?:-(-?[0-9]+)(?::(-?[0-9]+))?)?$`)

// ErrEmpty reports an empty range expression or an empty element of one.
var ErrEmpty = errors.New("framerange: empty range expression or element")

// List is the sorted list of frames that an OpenJD IntRangeExpr expands to.
type List []int

// element is a parsed IntRangeExpr element.
type element struct {
	text        string
	first, last int
	step        int
	isRange     bool
}

// Parse expands an OpenJD IntRangeExpr: comma separated elements of the forms n, a-b and a-b:s,
// with optional spaces around each element. A negative step counts down. Elements must not
// overlap. An error names the offending element.
func Parse(expr string) (List, error) {
	if strings.TrimSpace(expr) == "" {
		return nil, fmt.Errorf("%w: the expression is empty", ErrEmpty)
	}
	seen := map[int]bool{}
	var frames List
	for index, text := range strings.Split(expr, ",") {
		text = strings.TrimSpace(text)
		if text == "" {
			return nil, fmt.Errorf("%w: element %d is empty", ErrEmpty, index+1)
		}
		parsed, err := parseElement(text)
		if err != nil {
			return nil, err
		}
		if err := expand(parsed, seen, &frames); err != nil {
			return nil, err
		}
	}
	slices.Sort(frames)
	return frames, nil
}

func parseElement(text string) (element, error) {
	match := elementPattern.FindStringSubmatch(text)
	if match == nil {
		return element{}, fmt.Errorf("framerange: element %q is not an integer, an integer range a-b or a stepped range a-b:s", text)
	}
	first, err := strconv.Atoi(match[1])
	if err != nil {
		return element{}, fmt.Errorf("framerange: element %q: %w", text, err)
	}
	parsed := element{text: text, first: first, last: first, step: 1}
	if match[2] == "" {
		return parsed, nil
	}
	parsed.isRange = true
	if parsed.last, err = strconv.Atoi(match[2]); err != nil {
		return element{}, fmt.Errorf("framerange: element %q: %w", text, err)
	}
	if match[3] == "" {
		return parsed, nil
	}
	if parsed.step, err = strconv.Atoi(match[3]); err != nil {
		return element{}, fmt.Errorf("framerange: element %q: %w", text, err)
	}
	return parsed, nil
}

func expand(e element, seen map[int]bool, frames *List) error {
	if e.step == 0 {
		return fmt.Errorf("framerange: element %q: the step is zero", e.text)
	}
	if e.step > 0 && e.first > e.last {
		return fmt.Errorf("framerange: element %q: the start is greater than the end for a positive step", e.text)
	}
	if e.step < 0 && e.first < e.last {
		return fmt.Errorf("framerange: element %q: the start is less than the end for a negative step", e.text)
	}
	count := (e.last-e.first)/e.step + 1
	if count > maxExpandedFrames || len(*frames)+count > maxExpandedFrames {
		return fmt.Errorf("framerange: element %q: the expression expands to more than %d frames", e.text, maxExpandedFrames)
	}
	for frame := e.first; ; frame += e.step {
		if (e.step > 0 && frame > e.last) || (e.step < 0 && frame < e.last) {
			return nil
		}
		if seen[frame] {
			return fmt.Errorf("framerange: element %q overlaps an earlier element at frame %d", e.text, frame)
		}
		seen[frame] = true
		*frames = append(*frames, frame)
	}
}

// Canonical returns a short OpenJD form of the frames, for example 1-9:2. It reads the list
// from the lowest frame up and takes the longest evenly spaced run it can at each point, so
// that Parse(Canonical(l)) equals the sorted l.
func Canonical(list List) string {
	frames := slices.Clone(list)
	slices.Sort(frames)
	var parts []string
	for i := 0; i < len(frames); {
		end, step := runFrom(frames, i)
		length := end - i + 1
		switch {
		case length >= 3 && step == 1, length == 2 && step == 1:
			parts = append(parts, fmt.Sprintf("%d-%d", frames[i], frames[end]))
			i = end + 1
		case length >= 3:
			parts = append(parts, fmt.Sprintf("%d-%d:%d", frames[i], frames[end], step))
			i = end + 1
		default:
			parts = append(parts, strconv.Itoa(frames[i]))
			i++
		}
	}
	return strings.Join(parts, ",")
}

// runFrom returns the index of the last frame of the longest evenly spaced run that starts at
// index i, and the spacing. A lone frame is a run of length one with spacing zero.
func runFrom(frames []int, i int) (end, step int) {
	if i+1 >= len(frames) {
		return i, 0
	}
	step = frames[i+1] - frames[i]
	end = i + 1
	for end+1 < len(frames) && frames[end+1]-frames[end] == step {
		end++
	}
	return end, step
}
