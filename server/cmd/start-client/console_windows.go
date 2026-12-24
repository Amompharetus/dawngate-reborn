//go:build windows

package main

import (
	"os"
	"syscall"
)

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procAllocConsole  = kernel32.NewProc("AllocConsole")
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procGetStdHandle  = kernel32.NewProc("GetStdHandle")
	procSetStdHandle  = kernel32.NewProc("SetStdHandle")
)

const (
	attachParentProcess = ^uintptr(0) // (DWORD)-1
	stdInputHandle      = ^uintptr(9)
	stdOutputHandle     = ^uintptr(10)
	stdErrorHandle      = ^uintptr(11)
)

func rebindStdio() {
	if in, err := os.OpenFile("CONIN$", os.O_RDWR, 0); err == nil {
		os.Stdin = in
		procSetStdHandle.Call(stdInputHandle, in.Fd())
	}
	if out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout = out
		os.Stderr = out
		procSetStdHandle.Call(stdOutputHandle, out.Fd())
		procSetStdHandle.Call(stdErrorHandle, out.Fd())
	}
}

func ensureClassicConsole() {
	_, _, _ = procAllocConsole.Call()
	rebindStdio()
}

// attachParentConsoleIfNeeded attaches to the parent terminal when a -H=windowsgui exe is invoked
// interactively with CLI flags (e.g. "Dawngate Reborn.exe --version") and stdout isn't already piped.
func attachParentConsoleIfNeeded() {
	h, _, _ := procGetStdHandle.Call(stdOutputHandle)
	if h != 0 && h != uintptr(syscall.InvalidHandle) {
		var mode uint32
		if syscall.GetConsoleMode(syscall.Handle(h), &mode) == nil {
			return
		}
		if ft, err := syscall.GetFileType(syscall.Handle(h)); err == nil && (ft == syscall.FILE_TYPE_PIPE || ft == syscall.FILE_TYPE_DISK) {
			return
		}
	}
	if r, _, _ := procAttachConsole.Call(attachParentProcess); r != 0 {
		rebindStdio()
	}
}
