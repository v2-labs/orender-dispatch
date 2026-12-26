package rib

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ErrBinary reports binary-encoded RIB, which openRender does not read.
var ErrBinary = errors.New("rib: binary RIB is not supported")

// TokenKind says what a Token is.
type TokenKind int

// The kinds of token that follow a request name.
const (
	String TokenKind = iota + 1
	Number
	OpenBracket
	CloseBracket
)

// Token is one argument of a statement. Start and End are the byte offsets of the token in
// the decompressed text, so for a string they include the quotes. Text is the decoded value of
// a string and the source text of every other token. Line is the 1-based line where the token
// starts.
type Token struct {
	Kind  TokenKind
	Text  string
	Start int
	End   int
	Line  int
}

// Statement is a request and its arguments. Line is the 1-based line of the request name. The
// numbers inside an array are not among the Tokens: a mesh has millions, and nothing reads them.
type Statement struct {
	Name   string
	Line   int
	Tokens []Token
}

// Scan reads ASCII RIB from r, through compress/gzip when r begins with the gzip magic bytes,
// and returns its statements. It rejects binary RIB (a byte of 0x80 or above outside a string)
// with a reason that names the offset.
func Scan(r io.Reader) ([]Statement, error) {
	data, _, err := readSource(r)
	if err != nil {
		return nil, err
	}
	return scanText(data)
}

// readSource reads all of r and decompresses it when it is gzip. It reports whether it was.
func readSource(r io.Reader) (data []byte, compressed bool, err error) {
	buffered := bufio.NewReader(r)
	if magic, _ := buffered.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		zr, err := gzip.NewReader(buffered)
		if err != nil {
			return nil, true, fmt.Errorf("rib: gzip: %w", err)
		}
		data, err = io.ReadAll(zr)
		if err != nil {
			return nil, true, fmt.Errorf("rib: gzip: %w", err)
		}
		return data, true, nil
	}
	data, err = io.ReadAll(buffered)
	if err != nil {
		return nil, false, fmt.Errorf("rib: reading: %w", err)
	}
	return data, false, nil
}

// scanner holds the position in the text.
type scanner struct {
	data []byte
	pos  int
	line int
}

func scanText(data []byte) ([]Statement, error) {
	s := &scanner{data: data, line: 1}
	var statements []Statement
	depth := 0
	for {
		s.skipSpaceAndComments()
		if s.pos >= len(s.data) {
			return statements, nil
		}
		c := s.data[s.pos]
		switch {
		case c >= 0x80:
			return nil, fmt.Errorf("%w: byte 0x%02x at offset %d (line %d)", ErrBinary, c, s.pos, s.line)
		case isLetter(c):
			statements = append(statements, Statement{Name: s.identifier(), Line: s.line})
			depth = 0
			continue
		case len(statements) == 0:
			return nil, fmt.Errorf("rib: line %d: an argument before the first request", s.line)
		}
		if depth > 0 && isNumberStart(c) {
			if _, err := s.number(); err != nil {
				return nil, err
			}
			continue
		}
		token, err := s.argument()
		if err != nil {
			return nil, err
		}
		switch token.Kind {
		case OpenBracket:
			depth++
		case CloseBracket:
			depth = max(depth-1, 0)
		}
		last := &statements[len(statements)-1]
		last.Tokens = append(last.Tokens, token)
	}
}

func isLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func isNumberStart(c byte) bool {
	return c >= '0' && c <= '9' || c == '-' || c == '+' || c == '.'
}

func (s *scanner) skipSpaceAndComments() {
	for s.pos < len(s.data) {
		switch c := s.data[s.pos]; {
		case c == '\n':
			s.line++
			s.pos++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			s.pos++
		case c == '#':
			for s.pos < len(s.data) && s.data[s.pos] != '\n' {
				s.pos++
			}
		default:
			return
		}
	}
}

func (s *scanner) identifier() string {
	start := s.pos
	for s.pos < len(s.data) && (isLetter(s.data[s.pos]) || s.data[s.pos] >= '0' && s.data[s.pos] <= '9') {
		s.pos++
	}
	return string(s.data[start:s.pos])
}

func (s *scanner) argument() (Token, error) {
	start, line := s.pos, s.line
	switch c := s.data[s.pos]; {
	case c == '"':
		return s.str()
	case c == '[' || c == ']':
		s.pos++
		kind := OpenBracket
		if c == ']' {
			kind = CloseBracket
		}
		return Token{Kind: kind, Text: string(c), Start: start, End: s.pos, Line: line}, nil
	case isNumberStart(c):
		text, err := s.number()
		if err != nil {
			return Token{}, err
		}
		return Token{Kind: Number, Text: string(text), Start: start, End: s.pos, Line: line}, nil
	default:
		return Token{}, fmt.Errorf("rib: line %d: unexpected character %q at offset %d", line, c, start)
	}
}

// number reads and checks a number. It returns a slice of the source, so that a number nobody
// keeps costs no memory.
func (s *scanner) number() ([]byte, error) {
	start := s.pos
	for s.pos < len(s.data) && strings.IndexByte("0123456789+-.eE", s.data[s.pos]) >= 0 {
		s.pos++
	}
	text := s.data[start:s.pos]
	if _, err := strconv.ParseFloat(string(text), 64); err != nil {
		return nil, fmt.Errorf("rib: line %d: %q is not a number (offset %d)", s.line, text, start)
	}
	return text, nil
}

func (s *scanner) str() (Token, error) {
	start, line := s.pos, s.line
	s.pos++
	for s.pos < len(s.data) {
		switch s.data[s.pos] {
		case '"':
			s.pos++
			raw := s.data[start:s.pos]
			return Token{Kind: String, Text: decodeString(raw[1 : len(raw)-1]), Start: start, End: s.pos, Line: line}, nil
		case '\\':
			s.pos++
			if s.pos < len(s.data) && s.data[s.pos] == '\n' {
				s.line++
			}
		case '\n':
			s.line++
		}
		s.pos++
	}
	return Token{}, fmt.Errorf("rib: line %d: unterminated string starting at offset %d", line, start)
}

// decodeString applies RISpec 3.2's string escapes, as openRender's reader does: \n \r \t \b \f
// \\ and \", \ddd (one to three octal digits; \0 is dropped), a backslash and a newline (nothing)
// and a backslash before any other character (that character).
func decodeString(body []byte) string {
	if !bytes.Contains(body, []byte{'\\'}) {
		return string(body)
	}
	var out []byte
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' || i+1 >= len(body) {
			out = append(out, body[i])
			continue
		}
		i++
		switch c := body[i]; {
		case c == 'n':
			out = append(out, '\n')
		case c == 'r':
			out = append(out, '\r')
		case c == 't':
			out = append(out, '\t')
		case c == 'b':
			out = append(out, '\b')
		case c == 'f':
			out = append(out, '\f')
		case c == '\n':
		case c >= '0' && c <= '7':
			value, digits := 0, 0
			for digits < 3 && i < len(body) && body[i] >= '0' && body[i] <= '7' {
				value = value*8 + int(body[i]-'0')
				i++
				digits++
			}
			i--
			if b := byte(value); b != 0 {
				out = append(out, b)
			}
		default:
			out = append(out, c)
		}
	}
	return string(out)
}

// Quote returns s as a RIB string literal: it escapes the quote, the backslash and the control
// characters, and leaves bytes from 0x80 on as they are.
func Quote(s string) string {
	var out strings.Builder
	out.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			out.WriteString(`\"`)
		case c == '\\':
			out.WriteString(`\\`)
		case c == '\n':
			out.WriteString(`\n`)
		case c == '\t':
			out.WriteString(`\t`)
		case c == '\r':
			out.WriteString(`\r`)
		case c == '\b':
			out.WriteString(`\b`)
		case c == '\f':
			out.WriteString(`\f`)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&out, `\%03o`, c)
		default:
			out.WriteByte(c)
		}
	}
	out.WriteByte('"')
	return out.String()
}
