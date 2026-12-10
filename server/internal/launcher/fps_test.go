package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFPSSetting(t *testing.T) {
	cases := []struct {
		in   string
		want int
		bad  bool
	}{
		{"", DefaultFPS, false},
		{"  ", DefaultFPS, false},
		{"30", 30, false},
		{"100", 100, false},
		{"144", 144, false},
		{"240", 240, false},
		{"360", 360, false},
		{"0", 0, false},
		{"off", 0, false},
		{"OFF", 0, false},
		{"ingame", 0, false},
		{"disabled", 0, false},
		{"29", 0, true},
		{"361", 0, true},
		{"-1", 0, true},
		{"unlimited", 0, true},
	}
	for _, tc := range cases {
		got, err := fpsSetting(tc.in)
		if tc.bad {
			if err == nil {
				t.Errorf("fpsSetting(%q) = %d, nil; want error", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("fpsSetting(%q) = %d, %v; want %d, nil", tc.in, got, err, tc.want)
		}
	}
	cfg, err := ParseConfig(strings.NewReader(ClientConfigText), ClientConfigName)
	if err != nil {
		t.Fatal(err)
	}
	if cfg[FPSKey] != "240" {
		t.Errorf("ClientConfigText fps_cap = %q, want 240", cfg[FPSKey])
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
		"",
	}, "\r\n")
	want := strings.Join([]string{
		"# Dawngate Reborn.ini - Pre-configured for Dawngate Reborn",
		"server = 72.60.164.124",
		"server_name = Dawngate Reborn",
		"map_download = on",
		"fps_cap = 144",
		"",
	}, "\r\n")
	if got := migrateRebornClientIni(in); got != want {
		t.Errorf("migrateRebornClientIni:\ngot:\n%s\nwant:\n%s", got, want)
	}
	// Full ClientConfigText keeps its comment unchanged.
	full := strings.ReplaceAll(ClientConfigText, "\n", "\r\n")
	if got := migrateRebornClientIni(full); got != full {
		t.Errorf("migrateRebornClientIni unexpectedly modified ClientConfigText")
	}
}

func TestWriteFPSCapIni(t *testing.T) {
	p := filepath.Join(t.TempDir(), ClientConfigName)
	initial := "# Dawngate Reborn.ini\r\nserver = 72.60.164.124\r\nfps_cap = 240\r\n"
	if err := os.WriteFile(p, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFPSCapIni(p, 144); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if !strings.Contains(string(got), "fps_cap = 144\r\n") || !strings.Contains(string(got), "server = 72.60.164.124\r\n") {
		t.Fatalf("after set 144:\n%s", got)
	}
	if err := writeFPSCapIni(p, 0); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(p)
	if !strings.Contains(string(got), "fps_cap = off\r\n") {
		t.Fatalf("after set off:\n%s", got)
	}
	// Missing fps_cap key gets appended cleanly.
	p2 := filepath.Join(t.TempDir(), ClientConfigName)
	if err := os.WriteFile(p2, []byte("server = 72.60.164.124\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFPSCapIni(p2, 165); err != nil {
		t.Fatal(err)
	}
	got2, _ := os.ReadFile(p2)
	if string(got2) != "server = 72.60.164.124\r\nfps_cap = 165\r\n" {
		t.Fatalf("appended:\n%q", got2)
	}
}
