//go:build !windows

// Copyright (C) 2026 the Dawngate Reborn contributors.
// SPDX-License-Identifier: AGPL-3.0-only

package rebornui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Outside Windows the launcher only serves its page, for work on it and for the tests.

func fatal(text string) { fmt.Fprintln(os.Stderr, text) }

type system struct{ self string }

type child struct {
	cmd *exec.Cmd
	out *os.File
}

func (c *child) output() reader { return c.out }
func (c *child) wait() int      { c.cmd.Wait(); c.out.Close(); return c.cmd.ProcessState.ExitCode() }
func (c *child) kill()          { c.cmd.Process.Kill() }

func (system) start(exe, dir string, args []string) (process, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, w, w
	err = cmd.Start()
	w.Close()
	if err != nil {
		r.Close()
		return nil, err
	}
	return &child{cmd, r}, nil
}

func (system) terminal(string, string) error { return nil }
func (system) restart(string) error          { return nil }
func (system) openPath(p string) error       { fmt.Println("open", p); return nil }
func (s system) isSelf(exe string) bool      { return filepath.Clean(s.self) == filepath.Clean(exe) }

type shell struct{ logf func(string, ...any) }

func (s *shell) open(p *page, _ *App, _ string) { fmt.Println(p.url()) }
func (s *shell) show()                          {}
func (s *shell) gameStarted(int)                {}
func (s *shell) close()                         {}
