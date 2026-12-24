package launcher

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRebornCleanOldWaitsForAnOrdinaryStart(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, rebornOldExeName)
	keep := filepath.Join(dir, rebornExeName)
	for _, p := range []string{old, keep} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, env := range []string{UpdatedFromEnv, rebornCleanupEnv} {
		t.Setenv(UpdatedFromEnv, "")
		t.Setenv(rebornCleanupEnv, "")
		t.Setenv(env, "v1.1.8")
		if got := rebornCleanOld(dir); len(got) != 0 {
			t.Fatalf("%s set: deleted %v", env, got)
		}
		if _, err := os.Stat(old); err != nil {
			t.Fatalf("%s set: %v", env, err)
		}
	}
	t.Setenv(UpdatedFromEnv, "")
	t.Setenv(rebornCleanupEnv, "")
	if got := rebornCleanOld(dir); len(got) != 1 || got[0] != rebornOldExeName {
		t.Fatalf("ordinary start deleted %v", got)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("the program itself: %v", err)
	}
}
