package secrets

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
)

// ReadPassword reads one line from in. If in is a terminal, the prompt is written to out, echo
// is switched off while typing, and the entry is asked twice (§6.5: "without echo"). Otherwise
// (input piped in, e.g. from a password manager) one line is read and no prompt is shown.
func ReadPassword(in *os.File, out io.Writer, prompt string) ([]byte, error) {
	if !isTerminal(in) {
		return readLine(in)
	}
	first, err := readNoEcho(in, out, prompt)
	if err != nil {
		return nil, err
	}
	second, err := readNoEcho(in, out, "Repeat: ")
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(first, second) {
		return nil, errors.New("secrets: the two entries differ")
	}
	return first, nil
}

func readNoEcho(in *os.File, out io.Writer, prompt string) ([]byte, error) {
	fmt.Fprint(out, prompt)
	restore, err := disableEcho(in)
	if err != nil {
		return nil, err
	}
	line, err := readLine(in)
	restore()
	fmt.Fprintln(out)
	return line, err
}

// readLine reads up to the first newline byte by byte, so nothing after it is consumed.
func readLine(in io.Reader) ([]byte, error) {
	var line []byte
	b := make([]byte, 1)
	for len(line) <= 4096 {
		n, err := in.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				return bytes.TrimSuffix(line, []byte("\r")), nil
			}
			line = append(line, b[0])
		}
		if errors.Is(err, io.EOF) {
			if len(line) == 0 {
				return nil, errors.New("secrets: no input")
			}
			return bytes.TrimSuffix(line, []byte("\r")), nil
		}
		if err != nil {
			return nil, fmt.Errorf("secrets: read: %w", err)
		}
	}
	return nil, errors.New("secrets: input line too long")
}
