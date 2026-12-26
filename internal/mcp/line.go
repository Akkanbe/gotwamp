package mcp

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// maxLine limits one incoming message. The arguments of the tools take a few
// kilobytes at most.
//
//declscope:shared // connection.go tells the client
const maxLine = 1 << 20

// errLineTooLong reports a line of more than maxLine octets, which was
// skipped.
//
//declscope:shared // connection.go answers it
var errLineTooLong = errors.New("the message is too long")

// lineReader reads newline-delimited messages. It never holds more than
// maxLine octets of one.
type lineReader struct{ r *bufio.Reader }

//declscope:shared // connection.go reads its input with it
func newLineReader(r io.Reader) *lineReader { return &lineReader{r: bufio.NewReader(r)} }

// next returns the next line that is not blank, in memory of its own. After
// errLineTooLong it can go on; io.EOF is the end.
//
//declscope:shared // connection.go reads its input with it
func (l *lineReader) next() ([]byte, error) {
	for {
		line, err := l.read()
		if err == nil && len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		return line, err
	}
}

// read returns the next line, blank or not. The last one needs no newline.
func (l *lineReader) read() ([]byte, error) {
	var line []byte
	tooLong := false
	for {
		part, err := l.r.ReadSlice('\n')
		if len(line)+len(bytes.TrimSuffix(part, []byte("\n"))) > maxLine {
			line, tooLong = nil, true
		}
		if !tooLong {
			line = append(line, part...)
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case tooLong && (err == nil || errors.Is(err, io.EOF)):
			return nil, errLineTooLong // io.EOF comes again
		case errors.Is(err, io.EOF) && len(line) > 0:
			return line, nil
		}
		return line, err
	}
}
