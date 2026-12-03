// Package stdiorpc carries newline-delimited JSON messages over a child process's stdin and stdout: ReadLines reads the lines of any such stream without a length cap, and Conn runs JSON-RPC 2.0 over it on top of github.com/sourcegraph/jsonrpc2.
package stdiorpc

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
)

// ReadLines calls fn with every line of r, without its line ending, until r ends. Unlike bufio.Scanner there is no limit on line length, so one large message (an image, a big tool output) is read whole instead of ending the stream. It returns the error that stopped reading, or nil when r reached its end or was closed by its owner.
func ReadLines(r io.Reader, fn func(line []byte)) error {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			fn(trimLineEnding(line))
		}
		if err != nil {
			return readFailure(err)
		}
	}
}

// trimLineEnding drops a trailing "\n" or "\r\n", as bufio.ScanLines does.
func trimLineEnding(line []byte) []byte {
	line = bytes.TrimSuffix(line, []byte{'\n'})
	return bytes.TrimSuffix(line, []byte{'\r'})
}

// readFailure filters a read error down to a real failure: the end of the stream and a pipe closed by our own cleanup (exec.Cmd.Wait closes stdout) are not.
func readFailure(err error) error {
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}
