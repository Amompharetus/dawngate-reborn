package launcher

import (
	"os/exec"
	"syscall"
)

const createNewConsole uint32 = 0x00000010

// startDetachedUpdated spawns the updated DawngateReborn.exe in a fresh console window
// so the old executable can exit immediately and be deleted within milliseconds (no leftover .old.exe).
func startDetachedUpdated(exe string, args []string, extraEnv []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Env = append(cmd.Environ(), extraEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewConsole,
	}
	return cmd.Start()
}
