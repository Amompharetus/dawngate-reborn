package launcher

import (
	"bufio"
	"strings"
	"testing"
)

func TestPromptHidesAPassword(t *testing.T) {
	old := hideTyping
	defer func() { hideTyping = old }()
	var hidden, shown int
	hideTyping = func() (func(), bool) { hidden++; return func() { shown++ }, true }

	for q, secret := range map[string]bool{
		"  Password: ":                        true,
		"Choose a password (8 or more): ":     true,
		"First line\n  Repeat the password: ": true,
		"  Login name: ":                      false,
		"The password is saved.\n  Region: ":  false,
		"Reset the password? [Y/n]: ":         false,
	} {
		hidden, shown = 0, 0
		var out strings.Builder
		a, err := Prompt(bufio.NewReader(strings.NewReader("hunter22\r\nrest")), &out, q)
		if a != "hunter22" || err != nil {
			t.Errorf("%q: answer %q, %v", q, a, err)
		}
		if (hidden == 1) != secret || hidden != shown {
			t.Errorf("%q: hidden %d times, shown again %d times, want secret = %v", q, hidden, shown, secret)
		}
		if strings.Contains(out.String(), "hunter22") || strings.Contains(out.String(), "hidden while") != secret {
			t.Errorf("%q printed %q", q, out.String())
		}
	}

	// the console shows what is typed again also when the input ends
	hidden, shown = 0, 0
	if _, err := Prompt(bufio.NewReader(strings.NewReader("")), &strings.Builder{}, "Password: "); err == nil || shown != 1 {
		t.Errorf("at the end of the input: error %v, shown again %d times", err, shown)
	}
}
