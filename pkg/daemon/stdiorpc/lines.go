// Package stdiorpc carries newline-delimited JSON messages over a child process's stdin and stdout: LineReader reads the lines of any such stream without a length cap, and Conn runs JSON-RPC 2.0 over it on top of github.com/sourcegraph/jsonrpc2.
package stdiorpc

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"iter"
	"os"
)

// LineReader reads the lines of a process's output. Unlike bufio.Scanner it has no limit on line length, so one large message (an image, a big tool output) is read whole instead of ending the stream, and Err tells a failed read from the end of the output.
type LineReader struct {
	r   *bufio.Reader
	err error
}

func NewLineReader(r io.Reader) *LineReader {
	return &LineReader{r: bufio.NewReaderSize(r, 64*1024)}
}

// Lines yields every line without its line ending ("\n" or "\r\n", as bufio.ScanLines drops) until the output ends.
func (l *LineReader) Lines() iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		for {
			line, err := l.r.ReadBytes('\n')
			if len(line) > 0 {
				line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte{'\n'}), []byte{'\r'})
				if !yield(line) {
					return
				}
			}
			if err != nil {
				l.err = readFailure(err)
				return
			}
		}
	}
}

// Err is the failure that stopped Lines, nil when the output reached its end or was closed by its owner.
func (l *LineReader) Err() error { return l.err }

// readFailure filters a read error down to a real failure: the end of the stream and a pipe closed by our own cleanup (exec.Cmd.Wait closes stdout) are not.
func readFailure(err error) error {
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}
