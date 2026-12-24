package rebornapi

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"dawngate/server/internal/accounts"
	"dawngate/server/internal/store"
)

func TestFriendsNeedThePlayersToken(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hash, _ := accounts.Hash("a made up one")
	acct, err := st.Create(store.NewAccount{Name: "decade", Hash: hash}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	srv, err := Start(Config{Bind: "127.0.0.1", DataDir: dir, Store: st,
		Friends: func(userID int64) []byte { return fmt.Appendf(nil, `{"ok":true,"of":%d}`, userID) }})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	good, _ := srv.signToken(acct.UserID, "decade", hash, time.Now())
	old, _ := srv.signToken(acct.UserID, "decade", "another password's hash", time.Now())
	for _, c := range []struct {
		method, token string
		code          int
	}{{"GET", good, 200}, {"GET", "", 401}, {"GET", "x" + good, 401}, {"GET", old, 401}, {"POST", good, 405}} {
		req, _ := http.NewRequest(c.method, "http://"+srv.Addr()+"/api/friends", nil)
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != c.code || (c.code == 200) != (string(b) == fmt.Sprintf(`{"ok":true,"of":%d}`, acct.UserID)) {
			t.Errorf("%s with %.12q: %d %s", c.method, c.token, resp.StatusCode, b)
		}
	}
}
