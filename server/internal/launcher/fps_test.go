package launcher

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreferencesFPS(t *testing.T) {
	// Missing file -> DefaultFPS (240)
	p := filepath.Join(t.TempDir(), "Preferences", "Preferences.prop")
	if got := readPreferencesFPS(p); got != DefaultFPS {
		t.Fatalf("missing file: got %d, want %d", got, DefaultFPS)
	}
	// Creating from scratch writes OptionVersion 6 + OptionFrameRateLimit <idx>
	if err := writePreferencesFPS(p, 4); err != nil { // 144 FPS
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "OptionVersion 6\r\nOptionFrameRateLimit 4\r\n" {
		t.Fatalf("fresh Preferences.prop = %q", string(raw))
	}
	if got := readPreferencesFPS(p); got != 144 {
		t.Fatalf("read after fresh write = %d, want 144", got)
	}
	// Updating existing file preserves other entries and replaces OptionFrameRateLimit in place
	p2 := filepath.Join(t.TempDir(), "Preferences.prop")
	existing := "OptionVersion 6\r\nOptionDragGrab 1\r\nOptionFrameRateLimit 6\r\nOptionVsync 0\r\n"
	if err := os.WriteFile(p2, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writePreferencesFPS(p2, 7); err != nil { // 360 FPS
		t.Fatal(err)
	}
	got2, _ := os.ReadFile(p2)
	want2 := "OptionVersion 6\r\nOptionDragGrab 1\r\nOptionFrameRateLimit 7\r\nOptionVsync 0\r\n"
	if string(got2) != want2 {
		t.Fatalf("updated Preferences.prop:\ngot:  %q\nwant: %q", string(got2), want2)
	}
	if got := readPreferencesFPS(p2); got != 360 {
		t.Fatalf("read after update = %d, want 360", got)
	}
	// Appending when OptionFrameRateLimit is absent
	p3 := filepath.Join(t.TempDir(), "Preferences.prop")
	if err := os.WriteFile(p3, []byte("OptionVersion 6\r\nOptionDragGrab 0\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writePreferencesFPS(p3, 0); err != nil { // 30 FPS
		t.Fatal(err)
	}
	got3, _ := os.ReadFile(p3)
	if string(got3) != "OptionVersion 6\r\nOptionDragGrab 0\r\nOptionFrameRateLimit 0\r\n" {
		t.Fatalf("appended Preferences.prop = %q", string(got3))
	}
	if got := readPreferencesFPS(p3); got != 30 {
		t.Fatalf("read after append = %d, want 30", got)
	}
	// Out-of-range index in file falls back to DefaultFPS
	if err := os.WriteFile(p3, []byte("OptionFrameRateLimit 99\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readPreferencesFPS(p3); got != DefaultFPS {
		t.Fatalf("out-of-range index = %d, want %d", got, DefaultFPS)
	}
	// Out-of-range write fails
	if err := writePreferencesFPS(p3, -1); err == nil {
		t.Error("expected error for index -1")
	}
	if err := writePreferencesFPS(p3, len(FPSPresets)); err == nil {
		t.Error("expected error for out-of-range index")
	}
	// ClientConfigText must not include fps_cap and must have no unknown keys
	cfg, err := ParseConfig(strings.NewReader(ClientConfigText), ClientConfigName)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := cfg["fps_cap"]; has {
		t.Error("ClientConfigText should not contain fps_cap")
	}
	if u := cfg.Unknown(clientKeys...); len(u) != 0 {
		t.Errorf("unknown clientKeys: %v", u)
	}
}

func TestMigrateRebornClientIni(t *testing.T) {
	in := strings.Join([]string{
		"; Start-Client.ini - Pre-configured for Dawngate Reborn (North America)",
		"server = 72.60.164.124",
		"server_name = Dawngate Reborn (NA)",
		"discord = on",
		"discord_join = on",
		"map_download = on",
		"; Frame rate cap while focused (30 to 360; empty: 240). Alt-tabbed background stays at 30 FPS.",
		"fps = 144",
		"fps_cap = 240",
		"",
	}, "\r\n")
	want := strings.Join([]string{
		"# Dawngate Reborn.ini - Pre-configured for Dawngate Reborn",
		"server = 72.60.164.124",
		"server_name = Dawngate Reborn",
		"map_download = on",
		"",
	}, "\r\n")
	if got := migrateRebornClientIni(in); got != want {
		t.Errorf("migrateRebornClientIni:\ngot:\n%q\nwant:\n%q", got, want)
	}
	// Full ClientConfigText stays unchanged.
	full := strings.ReplaceAll(ClientConfigText, "\n", "\r\n")
	if got := migrateRebornClientIni(full); got != full {
		t.Errorf("migrateRebornClientIni unexpectedly modified ClientConfigText")
	}
}

func TestRebornFPSOptions(t *testing.T) {
	prefs := filepath.Join(t.TempDir(), "Preferences", "Preferences.prop")
	var out bytes.Buffer
	o := IO{Out: &out}
	cur := DefaultFPS
	// Invalid choice "9" then valid choice "5" (144 FPS)
	in := bufio.NewReader(strings.NewReader("9\n5\n"))
	if err := rebornFPSOptions(o, in, prefs, &cur); err != nil {
		t.Fatal(err)
	}
	if cur != 144 {
		t.Fatalf("cur = %d, want 144", cur)
	}
	if got := readPreferencesFPS(prefs); got != 144 {
		t.Fatalf("readPreferencesFPS = %d, want 144", got)
	}
	txt := out.String()
	for _, want := range []string{"1) 30 FPS", "7) 240 FPS", "8) 360 FPS", "Please type 1-8", "FPS cap set to 144 FPS."} {
		if !strings.Contains(txt, want) {
			t.Errorf("menu output missing %q:\n%s", want, txt)
		}
	}
	for _, forbidden := range []string{"Off (", "Custom ("} {
		if strings.Contains(txt, forbidden) {
			t.Errorf("menu output should not contain %q:\n%s", forbidden, txt)
		}
	}
}
