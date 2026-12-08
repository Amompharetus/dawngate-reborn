//go:build !windows

package launcher

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// PromptPassword reads a password line (plain read on non-Windows hosts/tests).
func PromptPassword(in *bufio.Reader, out io.Writer, question string) (string, error) {
	fmt.Fprint(out, question)
	line, err := in.ReadString('\n')
	if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
