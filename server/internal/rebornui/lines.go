// Copyright (C) 2026 the Dawngate Reborn contributors.
// SPDX-License-Identifier: AGPL-3.0-only

package rebornui

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// What Dawngate Reborn.exe prints, turned into what the screen says.

// eachLine calls f for every line. A line that is still being rewritten (ended by \r, a progress line) is not whole.
func eachLine(r io.Reader, f func(line string, whole bool)) {
	buf := make([]byte, 4096)
	var cur []byte
	for {
		n, err := r.Read(buf)
		for _, c := range buf[:n] {
			switch c {
			case '\n':
				f(strings.TrimRight(string(cur), " \r"), true)
				cur = cur[:0]
			case '\r':
				if len(cur) > 0 {
					f(strings.TrimRight(string(cur), " "), false)
				}
				cur = cur[:0]
			default:
				if len(cur) < 8<<10 {
					cur = append(cur, c)
				}
			}
		}
		if err != nil {
			if len(cur) > 0 {
				f(string(cur), true)
			}
			return
		}
	}
}

var (
	reGame    = regexp.MustCompile(`^The game starts \(game pid (\d+)`)
	rePct     = regexp.MustCompile(`^\s*(.+?): (\d{1,3})% \(([^/)]+) / ([^)]+)\)`)
	rePatch   = regexp.MustCompile(`^\s*patch\s+updating (.+) \(([^)]+)\) \.\.\.`)
	reProgram = regexp.MustCompile(`^\s*update\s+downloading (.+) \(([^,]+), ([^)]+)\)`)
	reZip     = regexp.MustCompile(`^\s*download\s+([\d.]+) MB of ([\d.]+) MB`)
)

func gameStarted(line string) (pid int, ok bool) {
	m := reGame.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	pid, _ = strconv.Atoi(m[1])
	return pid, true
}

// readLine is a line's step: its text ("": the step before goes on), detail and percent. ok is false for a line that
// says nothing to a player.
func readLine(line string) (text, detail string, pct int, ok bool) {
	t := strings.TrimSpace(line)
	if m := rePct.FindStringSubmatch(line); m != nil {
		pct, _ = strconv.Atoi(m[2])
		return "", strings.TrimSpace(m[3]) + " of " + strings.TrimSpace(m[4]), min(pct, 100), true
	}
	if m := rePatch.FindStringSubmatch(line); m != nil {
		return "Updating " + friendly(m[1]), m[2], -1, true
	}
	if m := reProgram.FindStringSubmatch(line); m != nil {
		ver := strings.TrimPrefix(strings.TrimPrefix(m[2], "v"), "V")
		return "Updating to Patch " + ver, m[3], -1, true
	}
	if m := reZip.FindStringSubmatch(line); m != nil {
		a, _ := strconv.ParseFloat(m[1], 64)
		b, _ := strconv.ParseFloat(m[2], 64)
		if b > 0 {
			return "Downloading the game", fmt.Sprintf("%s of %s", size(int64(a*(1<<20))), size(int64(b*(1<<20)))), int(a * 100 / b), true
		}
	}
	switch {
	case strings.HasPrefix(t, "download") && strings.Contains(t, "checking"):
		return "Checking the download", "", -1, true
	case strings.HasPrefix(t, "Checking the game copy"):
		return "Checking game files", "", -1, true
	case strings.HasPrefix(t, "patch") && (strings.Contains(t, "up to date") || strings.Contains(t, "client patched")):
		return "Game files are current", "", -1, true
	}
	return "", "", 0, false
}

// friendly names a game file for the screen.
func friendly(path string) string {
	p := strings.ToLower(path[strings.LastIndexAny(path, `/\`)+1:])
	for _, k := range [][2]string{{"itembalance", "item balance"}, {"balance", "balance"}, {"music", "music"}, {"chatlevel", "the interface"},
		{"cursor", "the interface"}, {"hud", "the interface"}, {"shop", "the shop"}, {"profile", "profiles"}, {"effects", "effects"},
		{"weaver", "Shapers"}, {"freia", "Shapers"}, {"abilities", "Shapers"}} {
		if strings.Contains(p, k[0]) {
			return k[1]
		}
	}
	return "game files"
}

// problemOf is why the program ended: its last paragraph (it prints an empty line before a failure).
func problemOf(tail []string, code int) string {
	i := len(tail)
	for i > 0 && strings.TrimSpace(tail[i-1]) == "" {
		i--
	}
	end := i
	for i > 0 && strings.TrimSpace(tail[i-1]) != "" && end-i < 6 {
		i--
	}
	var out []string
	for _, l := range tail[i:end] {
		out = append(out, strings.TrimSpace(l))
	}
	s := strings.Join(out, " ")
	if s == "" {
		return fmt.Sprintf("%s stopped (code %d). Open the logs for details.", gameExe, code)
	}
	if r := []rune(s); len(r) > 420 {
		s = string(r[:420]) + "..."
	}
	return s
}
