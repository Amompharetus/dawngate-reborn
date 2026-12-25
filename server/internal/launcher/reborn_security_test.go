package launcher

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRebornAPIBaseAutoHTTPSUpgrade(t *testing.T) {
	if got := rebornAPIBase(Config{RebornAPIKey: "http://72.60.164.124:42129"}); got != defaultRebornAPIBase {
		t.Fatalf("legacy IP http URL = %q, want %q", got, defaultRebornAPIBase)
	}
	if got := rebornAPIBase(Config{RebornAPIKey: "http://72.60.164.124:42129/"}); got != defaultRebornAPIBase {
		t.Fatalf("legacy IP http URL with slash = %q, want %q", got, defaultRebornAPIBase)
	}
	if got := rebornAPIBase(Config{RebornAPIKey: "https://dawngatereborn.com/reborn-api/"}); got != defaultRebornAPIBase {
		t.Fatalf("https URL = %q, want %q", got, defaultRebornAPIBase)
	}
	if got := rebornAPIBase(Config{RebornAPIKey: "http://127.0.0.1:42129"}); got != "http://127.0.0.1:42129" {
		t.Fatalf("local dev URL should remain untouched, got %q", got)
	}
}

func TestFetchRebornManifestEd25519Verification(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldPub := rebornManifestPubKeyHex
	rebornManifestPubKeyHex = hex.EncodeToString(pub)
	defer func() { rebornManifestPubKeyHex = oldPub }()

	manifestJSON := []byte(`{"version":"v1.1.9","files":[{"path":"Dawngate Reborn.exe","size":10,"sha256":"abcd"}]}`)
	goodSig := hex.EncodeToString(ed25519.Sign(priv, manifestJSON))

	// 1. Valid signature in header succeeds
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(rebornManifestSigHeader, goodSig)
		_, _ = w.Write(manifestJSON)
	}))
	defer srv.Close()

	m, err := fetchRebornManifest(srv.URL)
	if err != nil {
		t.Fatalf("valid signed manifest failed: %v", err)
	}
	if m.Version != "v1.1.9" || len(m.Files) != 1 {
		t.Fatalf("unexpected manifest: %+v", m)
	}

	// 2. Fallback to /api/manifest.sig when header is absent
	srvFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/manifest.sig" {
			_, _ = w.Write([]byte(goodSig + "\n"))
			return
		}
		_, _ = w.Write(manifestJSON)
	}))
	defer srvFallback.Close()
	if _, err := fetchRebornManifest(srvFallback.URL); err != nil {
		t.Fatalf("fallback /api/manifest.sig failed: %v", err)
	}

	// 3. Tampered manifest rejected
	srvTampered := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(rebornManifestSigHeader, goodSig)
		_, _ = w.Write([]byte(`{"version":"v1.1.9","files":[{"path":"Dawngate Reborn.exe","size":10,"sha256":"evil"}]}`))
	}))
	defer srvTampered.Close()
	if _, err := fetchRebornManifest(srvTampered.URL); err == nil {
		t.Fatalf("expected tampered manifest to be rejected")
	}

	// 4. Missing signature rejected
	srvUnsigned := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/manifest.sig" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(manifestJSON)
	}))
	defer srvUnsigned.Close()
	if _, err := fetchRebornManifest(srvUnsigned.URL); err == nil {
		t.Fatalf("expected unsigned manifest to be rejected")
	}

	// 5. Secondary authorized signing key succeeds
	pub2, priv2, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldExtra := rebornManifestExtraPubKeysHex
	rebornManifestExtraPubKeysHex = []string{hex.EncodeToString(pub2)}
	defer func() { rebornManifestExtraPubKeysHex = oldExtra }()
	sig2 := hex.EncodeToString(ed25519.Sign(priv2, manifestJSON))
	if err := verifyRebornManifestSig(manifestJSON, sig2); err != nil {
		t.Fatalf("secondary key verification failed: %v", err)
	}
}

func TestCheckManifestRollback(t *testing.T) {
	if err := checkManifestRollback("v1.1.9", "v1.1.9"); err != nil {
		t.Fatalf("same version should be allowed: %v", err)
	}
	if err := checkManifestRollback("v1.1.9", "v1.2.0"); err != nil {
		t.Fatalf("newer version should be allowed: %v", err)
	}
	if err := checkManifestRollback("v1.1.9", "v1.1.8"); err == nil {
		t.Fatalf("older patch version should be rejected")
	}
	if err := checkManifestRollback("v1.2.0", "v1.1.9"); err == nil {
		t.Fatalf("older minor version should be rejected")
	}
	if err := checkManifestRollback("dev", "v1.1.8"); err != nil {
		t.Fatalf("dev builds should not be blocked: %v", err)
	}
}
