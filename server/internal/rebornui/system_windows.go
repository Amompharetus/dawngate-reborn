// Copyright (C) 2026 the OpenDawngateServer contributors (the window's process, from appwindow_windows.go).
// Changed for Dawngate Reborn, December 2026.
// SPDX-License-Identifier: AGPL-3.0-only

package rebornui

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"dawngate/server/internal/rebornui/appwin"
)

const (
	createNoWindow   = 0x08000000
	createNewConsole = 0x00000010
)

var (
	user32                 = syscall.NewLazyDLL("user32.dll")
	shell32                = syscall.NewLazyDLL("shell32.dll")
	procMessageBoxW        = user32.NewProc("MessageBoxW")
	procEnumWindows        = user32.NewProc("EnumWindows")
	procGetWindowThreadPid = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible    = user32.NewProc("IsWindowVisible")
	procGetWindowRect      = user32.NewProc("GetWindowRect")
	procShellExecuteW      = shell32.NewProc("ShellExecuteW")
	procAllowSetForeground = user32.NewProc("AllowSetForegroundWindow")
	enumMu                 sync.Mutex
	enumPid                uint32
	enumFound              uintptr
	enumCallback           = syscall.NewCallback(enumWindow)
)

func fatal(text string) {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString("Dawngate Reborn")
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x10)
}

// system is the real runner.
type system struct{ self string }

type child struct {
	cmd *exec.Cmd
	out *os.File
}

func (c *child) output() reader { return c.out }

func (c *child) wait() int {
	c.cmd.Wait()
	c.out.Close()
	return c.cmd.ProcessState.ExitCode()
}

// kill ends the program and what it started (after an update of itself it runs as its own child).
func (c *child) kill() {
	k := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "taskkill.exe"), "/T", "/F", "/PID", strconv.Itoa(c.cmd.Process.Pid))
	k.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	if k.Run() != nil {
		c.cmd.Process.Kill()
	}
}

// start runs the program with a console that has no window: it sees that nobody can type, so it asks nothing, and an
// update of itself waits and goes on in the same output.
func (system) start(exe, dir string, args []string) (process, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, w, w
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	err = cmd.Start()
	w.Close()
	if err != nil {
		r.Close()
		return nil, err
	}
	return &child{cmd, r}, nil
}

func (system) terminal(exe, dir string) error {
	cmd := exec.Command(exe)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewConsole}
	cmd.Env = append(os.Environ(), "DAWNGATE_CLASSIC=1") // it stays in its terminal instead of opening the launcher again
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func (system) restart(exe string) error {
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = append(os.Environ(), envRestarted+"=1")
	return cmd.Start()
}

func (s system) isSelf(exe string) bool {
	return strings.EqualFold(filepath.Clean(s.self), filepath.Clean(exe))
}

func (system) openPath(p string) error {
	v, _ := syscall.UTF16PtrFromString("open")
	t, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return err
	}
	if r, _, err := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(t)), 0, 0, 1); r <= 32 {
		return err
	}
	return nil
}

func enumWindow(h, _ uintptr) uintptr {
	var pid uint32
	procGetWindowThreadPid.Call(h, uintptr(unsafe.Pointer(&pid)))
	if pid == enumPid {
		var r struct{ l, t, r, b int32 }
		v, _, _ := procIsWindowVisible.Call(h)
		procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
		if v != 0 && r.r-r.l > 100 && r.b-r.t > 100 {
			enumFound = h
			return 0
		}
	}
	return 1
}

func windowOf(pid int) uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumPid, enumFound = uint32(pid), 0
	procEnumWindows.Call(enumCallback, 0)
	return enumFound
}

// shell is the launcher's window: a second process of this program that holds the browser engine.
type shell struct {
	logf  func(string, ...any)
	mu    sync.Mutex
	stdin io.WriteCloser
	pid   int
	data  string
	page  *page
	app   *App
	away  bool // the window's process was ended for the time of the game
}

func (s *shell) open(p *page, app *App, data string) {
	s.page, s.app, s.data = p, app, data
	if s.start() {
		return
	}
	s.logf("no window of its own: using Microsoft Edge or the default browser")
	s.browser()
}

func (s *shell) start() bool {
	if v, ok := appwin.Available(); !ok {
		s.logf("no WebView2 runtime")
		return false
	} else {
		s.logf("WebView2 %s", v)
	}
	exe, _ := os.Executable()
	os.MkdirAll(s.data, 0o755)
	cmd := exec.Command(exe, appwin.ChildFlag)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	in, err1 := cmd.StdinPipe()
	out, err2 := cmd.StdoutPipe()
	if err1 != nil || err2 != nil || cmd.Start() != nil {
		return false
	}
	opt, _ := json.Marshal(appwin.Options{URL: s.page.url(), Data: s.data, Title: "Dawngate Reborn", Width: 1280, Height: 720,
		Background: 0x0e0c0d, Splash: true, DevTools: os.Getenv("DAWNGATE_LAUNCHER_DEVTOOLS") != ""})
	in.Write(append(opt, '\n'))
	ready := make(chan bool, 1) // true: the window is there; false: its process ended before
	go func() {
		opened := false
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			var e appwin.Event
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				continue
			}
			s.logf("window: %s %s", e.Event, e.Text)
			if e.Event == "ready" && !opened {
				opened = true
				ready <- true
			}
		}
		cmd.Wait()
		if !opened {
			ready <- false
			return
		}
		s.mu.Lock()
		s.stdin = nil
		away := s.away
		s.mu.Unlock()
		if !away {
			s.app.Close()
		} else if s.app.State().Phase != phInGame { // the game ended while the window was closing
			s.show()
		}
	}()
	select {
	case ok := <-ready:
		if !ok {
			return false
		}
	case <-time.After(15 * time.Second):
		cmd.Process.Kill()
		return false
	}
	s.mu.Lock()
	s.stdin, s.pid, s.away = in, cmd.Process.Pid, false
	s.mu.Unlock()
	return true
}

// browser shows the page without WebView2; a page that stops asking for a minute has been closed.
func (s *shell) browser() {
	edge := ""
	for _, e := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		if p := filepath.Join(os.Getenv(e), "Microsoft", "Edge", "Application", "msedge.exe"); os.Getenv(e) != "" && exists(p) {
			edge = p
			break
		}
	}
	if edge == "" || exec.Command(edge, "--app="+s.page.url(), "--user-data-dir="+s.data+"-edge", "--no-first-run", "--window-size=1296,759").Start() != nil {
		system{}.openPath(s.page.url())
	}
	go func() {
		for range time.Tick(5 * time.Second) {
			if time.Now().Unix()-s.page.seen.Load() > 60 {
				s.app.Close()
				return
			}
		}
	}()
}

func (s *shell) send(c appwin.Command) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stdin == nil {
		return false
	}
	b, _ := json.Marshal(c)
	_, err := s.stdin.Write(append(b, '\n'))
	return err == nil
}

func (s *shell) show() {
	s.mu.Lock()
	pid := s.pid
	s.mu.Unlock()
	if pid != 0 {
		procAllowSetForeground.Call(uintptr(pid))
	}
	if s.send(appwin.Command{Cmd: "focus"}) || s.page == nil {
		return
	}
	s.mu.Lock()
	away := s.away
	s.away = false
	s.mu.Unlock()
	if away { // the game ended, or the player asked for the launcher during it
		go s.start()
		return
	}
	// the window was closed while the game ran, and the player started the launcher again
	s.app.mu.Lock()
	again := s.app.quit && s.app.st.Phase == phInGame
	if again {
		s.app.quit = false
	}
	s.app.mu.Unlock()
	if again {
		go s.start()
	}
}

// gameStarted gives the game the screen: its window comes to the front and the launcher's ends, with the browser
// engine in it, so the game has the memory. show brings it back after the game.
func (s *shell) gameStarted(pid int) {
	s.send(appwin.Command{Cmd: "yield", PID: uint32(pid)})
	go func() {
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(150 * time.Millisecond) {
			if h := windowOf(pid); h != 0 {
				s.send(appwin.Command{Cmd: "front", HWND: uint64(h)})
				time.Sleep(300 * time.Millisecond)
				break
			}
		}
		if s.app.State().Phase == phInGame {
			time.Sleep(2 * time.Second)
			s.mu.Lock()
			s.away = s.stdin != nil
			s.mu.Unlock()
			s.send(appwin.Command{Cmd: "close"})
		}
	}()
}

func (s *shell) close() {
	if s.send(appwin.Command{Cmd: "close"}) {
		time.Sleep(400 * time.Millisecond)
	}
}
