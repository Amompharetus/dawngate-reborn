package rebornapi

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"dawngate/server/internal/store"
)

func TestAccountAndManifestFlow(t *testing.T) {
	dir := t.TempDir()
	upDir := filepath.Join(dir, "updates")
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(filepath.Join(upDir, "Dawngate-Data", "client", "Dawngate", "game", "Data"), 0o755); err != nil {
		t.Fatal(err)
	}
	modPath := filepath.Join(upDir, "Dawngate-Data", "client", "Dawngate", "game", "Data", "zz_Test.snap")
	if err := os.WriteFile(modPath, []byte("hello-dawngate-reborn"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(upDir, "retired.json"), []byte(`["Dawngate-Data/client/Dawngate/game/Data/old.snap"]`), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dataDir, store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ended := int64(0)
	srv, err := Start(Config{
		Bind:        "127.0.0.1",
		Port:        0,
		UpdatesDir:  upDir,
		DataDir:     dataDir,
		Version:     "v1.0.4",
		Store:       st,
		EndSessions: func(uid int64) { ended = uid },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	base := "http://" + srv.Addr()

	// 1. Manifest
	resp, err := http.Get(base + "/api/manifest")
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if m.Version != "v1.0.4" || len(m.Files) != 1 || len(m.Retired) != 1 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	// 2. Download file
	resp, err = http.Get(base + "/files/" + m.Files[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "hello-dawngate-reborn" {
		t.Fatalf("unexpected file body: %q", string(body))
	}
	// Traversal rejected
	resp, err = http.Get(base + "/files/../data/reborn_api.key")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on traversal, got %d", resp.StatusCode)
	}

	// 3. Register
	regBody, _ := json.Marshal(map[string]string{"name": "TestFriend", "password": "Password123!"})
	resp, err = http.Post(base+"/api/account/register", "application/json", bytes.NewReader(regBody))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register status = %d", resp.StatusCode)
	}
	var regOut struct {
		OK    bool   `json:"ok"`
		Name  string `json:"name"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&regOut)
	resp.Body.Close()
	if !regOut.OK || regOut.Token == "" {
		t.Fatalf("bad register response: %+v", regOut)
	}

	// Duplicate register rejected
	resp, _ = http.Post(base+"/api/account/register", "application/json", bytes.NewReader(regBody))
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate, got %d", resp.StatusCode)
	}

	// 4. Me with bearer token
	req, _ := http.NewRequest("GET", base+"/api/account/me", nil)
	req.Header.Set("Authorization", "Bearer "+regOut.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("/me failed: %v status=%d", err, resp.StatusCode)
	}
	resp.Body.Close()

	// 5. Change password via bearer token
	pwBody, _ := json.Marshal(map[string]string{"new_password": "NewPassword456!"})
	req, _ = http.NewRequest("POST", base+"/api/account/password", bytes.NewReader(pwBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+regOut.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("/password failed: %v", err)
	}
	var pwOut struct {
		OK    bool   `json:"ok"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&pwOut)
	resp.Body.Close()
	if !pwOut.OK || pwOut.Token == "" || ended == 0 {
		t.Fatalf("bad password change: %+v ended=%d", pwOut, ended)
	}

	// 6. Old token must now be invalid!
	req, _ = http.NewRequest("GET", base+"/api/account/me", nil)
	req.Header.Set("Authorization", "Bearer "+regOut.Token)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old token 401 after password change, got %d", resp.StatusCode)
	}

	// 7. New password logs in cleanly
	loginBody, _ := json.Marshal(map[string]string{"name": "TestFriend", "password": "NewPassword456!"})
	resp, err = http.Post(base+"/api/account/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("login with new password failed: %v", err)
	}
	resp.Body.Close()

	// 8. Change username via bearer token
	renameBody, _ := json.Marshal(map[string]string{"new_name": "RenamedFriend24Chars"})
	req, _ = http.NewRequest("POST", base+"/api/account/username", bytes.NewReader(renameBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+pwOut.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("/username failed: %v status=%d", err, resp.StatusCode)
	}
	var renOut struct {
		OK    bool   `json:"ok"`
		Name  string `json:"name"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&renOut)
	resp.Body.Close()
	if !renOut.OK || renOut.Name != "RenamedFriend24Chars" || renOut.Token == "" {
		t.Fatalf("bad rename response: %+v", renOut)
	}
	// Old token (with old username) must now fail /me
	req, _ = http.NewRequest("GET", base+"/api/account/me", nil)
	req.Header.Set("Authorization", "Bearer "+pwOut.Token)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old token 401 after username change, got %d", resp.StatusCode)
	}
	// Login with new username succeeds; >24 char username rejected
	loginNew, _ := json.Marshal(map[string]string{"name": "RenamedFriend24Chars", "password": "NewPassword456!"})
	resp, err = http.Post(base+"/api/account/login", "application/json", bytes.NewReader(loginNew))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("login with renamed username failed: %v", err)
	}
	resp.Body.Close()
	tooLong, _ := json.Marshal(map[string]string{"new_name": "ThisUsernameIs25CharsLong"})
	req, _ = http.NewRequest("POST", base+"/api/account/username", bytes.NewReader(tooLong))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+renOut.Token)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for 25-char username, got %d", resp.StatusCode)
	}

	// 9. Gzip compression on compressible files with spaces ("Dawngate Reborn.exe")
	rawExe := bytes.Repeat([]byte("DAWNGATE-REBORN-EXE-DATA-"), 2000)
	if err := os.WriteFile(filepath.Join(upDir, "Dawngate Reborn.exe"), rawExe, 0o644); err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{DisableCompression: true}
	rawClient := &http.Client{Transport: tr}
	req, _ = http.NewRequest("GET", base+"/files/Dawngate%20Reborn.exe", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err = rawClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected Content-Encoding: gzip, got %q", resp.Header.Get("Content-Encoding"))
	}
	gzBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if len(gzBytes) >= len(rawExe) {
		t.Fatalf("expected compressed size < %d, got %d", len(rawExe), len(gzBytes))
	}
	zr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zr)
	zr.Close()
	if err != nil || !bytes.Equal(plain, rawExe) {
		t.Fatalf("gzipped body did not round-trip cleanly: err=%v len=%d", err, len(plain))
	}
}

func TestSignedManifestAndProxyGuards(t *testing.T) {
	dir := t.TempDir()
	upDir := filepath.Join(dir, "updates")
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(upDir, 0o755); err != nil {
		t.Fatal(err)
	}
	signedJSON := []byte(`{"version":"v1.1.9","files":[{"path":"Dawngate Reborn.exe","size":4,"sha256":"deadbeef"}]}` + "\n")
	sigHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(upDir, manifestFile), signedJSON, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(upDir, manifestSigFile), []byte(sigHex+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dataDir, store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv, err := Start(Config{
		Bind:       "127.0.0.1",
		Port:       0,
		UpdatesDir: upDir,
		DataDir:    dataDir,
		Version:    "v1.1.9",
		Store:      st,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	base := "http://" + srv.Addr()

	// Exact signed manifest bytes + header
	resp, err := http.Get(base + "/api/manifest")
	if err != nil {
		t.Fatal(err)
	}
	gotBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Equal(gotBody, signedJSON) {
		t.Fatalf("manifest bytes changed: got %q want %q", gotBody, signedJSON)
	}
	if gotSig := resp.Header.Get(ManifestSigHeader); gotSig != sigHex {
		t.Fatalf("manifest sig header = %q, want %q", gotSig, sigHex)
	}

	// /api/manifest.sig returns signature
	resp, err = http.Get(base + "/api/manifest.sig")
	if err != nil {
		t.Fatal(err)
	}
	sigBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(bytes.TrimSpace(sigBody)) != sigHex {
		t.Fatalf("/api/manifest.sig status=%d body=%q", resp.StatusCode, string(sigBody))
	}

	// manifest.json and manifest.json.sig must not be served under /files/
	for _, hidden := range []string{"manifest.json", "manifest.json.sig"} {
		resp, err = http.Get(base + "/files/" + hidden)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for /files/%s, got %d", hidden, resp.StatusCode)
		}
	}

	// /api/live allowed directly from localhost, rejected if X-Real-IP / X-Forwarded-For present
	resp, err = http.Get(base + "/api/live")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on direct localhost /api/live, got %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", base+"/api/live", nil)
	req.Header.Set("X-Real-IP", "203.0.113.5")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on proxied /api/live, got %d", resp.StatusCode)
	}
}
