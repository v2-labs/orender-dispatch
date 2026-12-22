package bundle

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/rib"
)

// The rule ids of the Display checks (contracts/bundle-format.md, "Verification rules").
const (
	RuleDisplayOutsideOutput = "display-outside-output"
	RuleDisplayStub          = "display-stub"
	RuleDisplayFramebuffer   = "display-framebuffer"
	RuleNoDisplay            = "no-display"
)

// noDisplayOutput is the file orender writes in its working directory when a frame has no
// Display statement (research R4).
const noDisplayOutput = "ri.tif"

// maxStubWidth bounds the width of a #<width>f stub.
const maxStubWidth = 255

// DisplayStubError says that a Display name holds a stub whose expansion is not the same in a
// task as in a direct run, or that openRender does not know.
type DisplayStubError struct {
	Stub    string
	Message string
}

// Error describes the stub.
func (e *DisplayStubError) Error() string { return e.Stub + ": " + e.Message }

// ExpandDisplay expands the stubs of a Display name the way openRender's getDisplayName does
// (research R4): #f and #<width>f are the frame number, zero-padded to the width, #d is the
// display type, #p and #P are 0, ## is #, and a leading + is dropped. #s, #n and #h differ
// between a task and a direct run, and #f has no value without a frame (haveFrame false): each
// is reported and left as written, and so is a stub openRender does not know.
func ExpandDisplay(name, displayType string, frame int, haveFrame bool) (string, []*DisplayStubError) {
	name = strings.TrimPrefix(name, "+")
	var out strings.Builder
	var problems []*DisplayStubError
	for i := 0; i < len(name); {
		if name[i] != '#' {
			out.WriteByte(name[i])
			i++
			continue
		}
		start := i
		i++
		digits := i
		for i < len(name) && name[i] >= '0' && name[i] <= '9' {
			i++
		}
		if i == len(name) {
			problems = append(problems, &DisplayStubError{Stub: name[start:], Message: "a # that ends the name starts no stub"})
			out.WriteString(name[start:])
			break
		}
		width, _ := strconv.Atoi(name[digits:i])
		verb := name[i]
		i++
		stub := name[start:i]
		switch verb {
		case 'f':
			switch {
			case !haveFrame:
				problems = append(problems, &DisplayStubError{Stub: stub, Message: "the frame number is only known inside a FrameBegin block"})
				out.WriteString(stub)
			case width > maxStubWidth:
				problems = append(problems, &DisplayStubError{Stub: stub, Message: fmt.Sprintf("the width is above %d", maxStubWidth)})
				out.WriteString(stub)
			default:
				fmt.Fprintf(&out, "%0*d", width, frame)
			}
		case 'd':
			out.WriteString(displayType)
		case 'p', 'P':
			out.WriteByte('0')
		case '#':
			out.WriteByte('#')
		case 's', 'n', 'h':
			problems = append(problems, &DisplayStubError{Stub: stub, Message: "its value differs between a task and a direct run, and between workers"})
			out.WriteString(stub)
		default:
			problems = append(problems, &DisplayStubError{Stub: stub, Message: "openRender knows no such display stub"})
			out.WriteString(stub)
		}
	}
	return out.String(), problems
}

// displayFinding is a violation of a Display rule.
type displayFinding struct {
	Rule      string
	File      string
	Line      int
	Statement string
	Message   string
}

// display is one Display statement in effect.
type display struct {
	name, kind string
	file       string
	line       int
	statement  string
}

// displayOutputs computes the expected outputs of frames from the statements of one scene RIB,
// and the violations of the Display rules. For the sequence layout, frames are the frames asked
// for. For the per-frame layout, frames holds the one frame the file stands for.
//
// A Display is part of the options in effect: a Display with no leading + replaces the earlier
// ones, one with + adds to them, and FrameEnd restores what FrameBegin found. A frame is rendered
// with the Displays in effect at its FrameEnd, and its #f is the number of its FrameBegin. A
// scene with no FrameBegin has one set of Displays: in the sequence layout each requested frame
// takes it, in the per-frame layout it is the file's frame, which has no #f value.
func displayOutputs(statements []located, layout string, frames []int) (map[int][]string, []displayFinding) {
	blocks, top := displaysByBlock(statements)
	c := &displayCollector{outputs: map[int][]string{}, seen: map[string]bool{}}
	switch {
	case layout == LayoutPerFrame && len(frames) == 1:
		c.perFrame(frames[0], blocks, top)
	case len(blocks) == 0:
		for _, frame := range frames {
			c.frame(frame, frame, true, top)
		}
	default:
		for _, frame := range frames {
			if list, ok := blocks[frame]; ok {
				c.frame(frame, frame, true, list)
			}
		}
	}
	return c.outputs, c.findings
}

// displaysByBlock returns the Displays in effect at the FrameEnd of each FrameBegin block, by
// frame number, and the Displays in effect outside every block at the end of the file.
func displaysByBlock(statements []located) (blocks map[int][]display, top []display) {
	blocks = map[int][]display{}
	var saved []display
	frame, inBlock := 0, false
	current := []display{}
	for _, st := range statements {
		switch st.Name {
		case "FrameBegin":
			saved, inBlock = slices.Clone(current), true
			frame = frameNumber(st.Statement)
		case "FrameEnd":
			if inBlock {
				blocks[frame] = append(blocks[frame], current...)
				current, inBlock = saved, false
			}
		case "Display":
			if d, ok := displayOf(st); ok {
				if strings.HasPrefix(d.name, "+") {
					current = append(current, d)
				} else {
					current = []display{d}
				}
			}
		}
	}
	if inBlock {
		blocks[frame] = append(blocks[frame], current...)
		current = saved
	}
	return blocks, current
}

func displayOf(st located) (display, bool) {
	args := stringArguments(st.Statement)
	if len(args) < 2 {
		return display{}, false
	}
	return display{name: args[0].Text, kind: args[1].Text, file: st.File, line: st.Line, statement: statementText(st.Statement)}, true
}

// frameNumber reads the number of a FrameBegin statement; it is 0 when there is none.
func frameNumber(st rib.Statement) int {
	for _, token := range st.Tokens {
		if token.Kind != rib.Number {
			continue
		}
		if f, err := strconv.ParseFloat(token.Text, 64); err == nil {
			return int(f)
		}
	}
	return 0
}

// frameNumbers returns the sorted, distinct numbers of the FrameBegin statements.
func frameNumbers(statements []located) []int {
	var numbers []int
	for _, st := range statements {
		if st.Name == "FrameBegin" {
			numbers = append(numbers, frameNumber(st.Statement))
		}
	}
	slices.Sort(numbers)
	return slices.Compact(numbers)
}

// displayCollector gathers the outputs and the findings of displayOutputs. A finding is kept
// once for each statement and rule, however many frames it applies to.
type displayCollector struct {
	outputs  map[int][]string
	findings []displayFinding
	seen     map[string]bool
}

// perFrame handles the one frame a per-frame file stands for. With FrameBegin blocks, each
// block's Displays are expanded with the block's own frame number.
func (c *displayCollector) perFrame(frame int, blocks map[int][]display, top []display) {
	if len(blocks) == 0 {
		c.frame(frame, 0, false, top)
		return
	}
	numbers := make([]int, 0, len(blocks))
	for number := range blocks {
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	for _, number := range numbers {
		c.frame(frame, number, true, blocks[number])
	}
}

// frame expands the displays of one frame into c.outputs[key], with number as the value of #f.
func (c *displayCollector) frame(key, number int, haveFrame bool, displays []display) {
	if len(displays) == 0 {
		c.outputs[key] = append(c.outputs[key], noDisplayOutput)
		c.add(displayFinding{Rule: RuleNoDisplay, Message: fmt.Sprintf("frame %d has no Display: orender would write %s at the bundle root", key, noDisplayOutput)})
		return
	}
	for _, d := range displays {
		name, problems := ExpandDisplay(d.name, d.kind, number, haveFrame)
		c.outputs[key] = append(c.outputs[key], name)
		for _, problem := range problems {
			c.add(displayFinding{Rule: RuleDisplayStub, File: d.file, Line: d.line, Statement: d.statement, Message: problem.Error()})
		}
		switch {
		case d.kind == "framebuffer":
			c.add(displayFinding{Rule: RuleDisplayFramebuffer, File: d.file, Line: d.line, Statement: d.statement,
				Message: "a framebuffer display writes no file and needs a window"})
		case len(problems) == 0 && !underOutput(name):
			c.add(displayFinding{Rule: RuleDisplayOutsideOutput, File: d.file, Line: d.line, Statement: d.statement,
				Message: fmt.Sprintf("%q does not lie under %s/", name, OutputDir)})
		}
	}
}

func (c *displayCollector) add(f displayFinding) {
	key := fmt.Sprintf("%s\x00%s\x00%d\x00%s", f.Rule, f.File, f.Line, f.Statement)
	if f.Line == 0 {
		key += "\x00" + f.Message
	}
	if c.seen[key] {
		return
	}
	c.seen[key] = true
	c.findings = append(c.findings, f)
}

// underOutput reports whether a Display name, relative to the bundle root, lies under output/
// once its . and .. components are resolved.
func underOutput(name string) bool {
	if strings.HasPrefix(name, "/") {
		return false
	}
	cleaned := path.Clean(name)
	return strings.HasPrefix(cleaned, OutputDir+"/")
}
