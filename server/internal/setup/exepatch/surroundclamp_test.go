package exepatch

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestSurroundClamp(t *testing.T) {
	code := surroundClampCode()
	t.Logf("surroundclamp cave: %d bytes hex=%s", len(code), hex.EncodeToString(code))

	orig := SyntheticExe()
	p, _, err := Patch(orig, modA, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Describe(p)
	if err != nil {
		t.Fatal(err)
	}
	if d["surroundclamp"] != "on" {
		t.Fatalf("surroundclamp = %q, want on", d["surroundclamp"])
	}
	d0, err := Describe(orig)
	if err != nil {
		t.Fatal(err)
	}
	if d0["surroundclamp"] != "as-shipped" {
		t.Fatalf("orig surroundclamp = %q, want as-shipped", d0["surroundclamp"])
	}
}

// A borderless match takes the monitor's whole rect before either clamp can shrink it, so it fills any monitor,
// 32:9 and Surround included.
func TestSurroundClampBorderlessMatchFillsTheMonitor(t *testing.T) {
	code := surroundClampCode()
	lobby := bytes.Index(code, append(mustHex("803d"), le32(surroundLobbyFlag)...))
	fill := bytes.Index(code, mustHex("8b450489463c"+"8b4508894640"+"8b450c894644"+"8b4510894648"+"e9"))
	aspect := bytes.Index(code, mustHex("6bcf09"+"6bd316"))
	clamp := bytes.Index(code, mustHex("8b4d1c2b4d14"))
	if lobby < 0 || lobby > fill || fill > aspect || aspect > clamp {
		t.Fatalf("lobby check at %d, fill at %d, aspect clamp at %d, work-area clamp at %d", lobby, fill, aspect, clamp)
	}
}
