package rib

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
)

// Change records one replacement a rewrite made. Old and New are decoded string values.
type Change struct {
	Line int
	Old  string
	New  string
}

// Func decides whether a string token is replaced. It sees the statement the token belongs to
// and the token, and returns the new decoded value when replace is true.
type Func func(st Statement, tok Token) (replacement string, replace bool)

// Rewrite copies src to dst, replacing the string tokens fn asks for. Everything else is copied
// byte for byte, so a rewrite that changes nothing gives an identical file. A gzip source gives
// a gzip result. It returns the changes it made.
func Rewrite(src io.Reader, dst io.Writer, fn Func) ([]Change, error) {
	data, compressed, err := readSource(src)
	if err != nil {
		return nil, err
	}
	statements, err := scanText(data)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	var changes []Change
	copied := 0
	for _, st := range statements {
		for _, tok := range st.Tokens {
			if tok.Kind != String {
				continue
			}
			replacement, replace := fn(st, tok)
			if !replace || replacement == tok.Text {
				continue
			}
			out.Write(data[copied:tok.Start])
			out.WriteString(Quote(replacement))
			copied = tok.End
			changes = append(changes, Change{Line: tok.Line, Old: tok.Text, New: replacement})
		}
	}
	out.Write(data[copied:])
	if err := write(dst, out.Bytes(), compressed); err != nil {
		return nil, err
	}
	return changes, nil
}

func write(dst io.Writer, data []byte, compress bool) error {
	if !compress {
		if _, err := dst.Write(data); err != nil {
			return fmt.Errorf("rib: writing: %w", err)
		}
		return nil
	}
	zw := gzip.NewWriter(dst)
	if _, err := zw.Write(data); err != nil {
		return fmt.Errorf("rib: writing gzip: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("rib: writing gzip: %w", err)
	}
	return nil
}
