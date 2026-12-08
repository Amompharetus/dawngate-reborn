//go:build !windows

package launcher

import (
	"os"
	"os/exec"
)

func startDetachedUpdated(exe string, args []string, extraEnv []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(cmd.Environ(), extraEnv...)
	return cmd.Start()
}
