package launcher

import (
	"testing"
)

func TestRememberPasswordLifecycle(t *testing.T) {
	dir := t.TempDir()

	if _, ok := loadRememberedPassword(dir); ok {
		t.Fatal("expected empty remember_pw initially")
	}

	if err := saveRememberedPassword(dir, "Amompharetus", "s3cr3t!Pass"); err != nil {
		t.Fatalf("save: %v", err)
	}
	rp, ok := loadRememberedPassword(dir)
	if !ok || !rp.Enabled || rp.Account != "Amompharetus" || rp.Password != "s3cr3t!Pass" {
		t.Fatalf("loaded = %+v (ok=%v)", rp, ok)
	}

	// Password update through launcher updates the remembered password automatically
	updateRememberedPassword(dir, "Amompharetus", "NewPass#2026")
	rp, ok = loadRememberedPassword(dir)
	if !ok || rp.Password != "NewPass#2026" {
		t.Fatalf("after password update = %+v (ok=%v)", rp, ok)
	}

	// Username update keeps remembered password aligned
	updateRememberedAccount(dir, "NewName")
	rp, ok = loadRememberedPassword(dir)
	if !ok || rp.Account != "NewName" || rp.Password != "NewPass#2026" {
		t.Fatalf("after username update = %+v (ok=%v)", rp, ok)
	}

	// Switching to a different account clears it
	clearRememberedIfDifferent(dir, "OtherUser")
	if _, ok := loadRememberedPassword(dir); ok {
		t.Fatal("expected cleared after switching account")
	}

	// Updating password when Remember Password was NOT enabled stays disabled
	updateRememberedPassword(dir, "OtherUser", "ShouldNotSave")
	if _, ok := loadRememberedPassword(dir); ok {
		t.Fatal("updateRememberedPassword must not enable remembering when disabled")
	}
}

func TestSplitRememberFlag(t *testing.T) {
	cases := []struct {
		in      string
		wantTag string
		wantFlg int
	}{
		{"a~r", "a", 1},
		{"a~n", "a", -1},
		{"~r", "", 1},
		{"~n", "", -1},
		{"a", "a", 0},
		{"", "", 0},
	}
	for _, tc := range cases {
		gotTag, gotFlg := splitRememberFlag(tc.in)
		if gotTag != tc.wantTag || gotFlg != tc.wantFlg {
			t.Errorf("splitRememberFlag(%q) = (%q, %d), want (%q, %d)", tc.in, gotTag, gotFlg, tc.wantTag, tc.wantFlg)
		}
	}
}
