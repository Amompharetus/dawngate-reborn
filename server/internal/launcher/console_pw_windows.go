package launcher

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// PromptPassword reads a password line from stdin, showing typed characters clearly.
func PromptPassword(in *bufio.Reader, out io.Writer, question string) (string, error) {
	fmt.Fprint(out, question)
	line, err := in.ReadString('\n')
	if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
