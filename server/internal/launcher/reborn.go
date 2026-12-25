package launcher

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"dawngate/server/internal/accounts"
	"dawngate/server/internal/setup"
	"dawngate/server/internal/version"
)

const (
	// RebornAPIKey is the Dawngate Reborn.ini key naming Dawngate Reborn's account & auto-update server
	// (e.g. http://72.60.164.124:42129). Empty disables Dawngate Reborn's custom updater/account API.
	RebornAPIKey = "reborn_api"
	// ServerNameKey is the optional friendly label for Dawngate Reborn.ini's server= entry in the picker.
	ServerNameKey = "server_name"

	rebornExeName     = "Dawngate Reborn.exe"
	rebornOldExeName  = "Dawngate Reborn.old.exe"
	rebornAccountFile = "Dawngate Reborn Account.json"

	rebornCleanupEnv        = "DAWNGATE_CLEANUP_FILES"
	defaultRebornAPIBase    = "https://dawngatereborn.com/reborn-api"
	legacyRebornAPIHost     = "72.60.164.124:42129"
	rebornManifestSigHeader = "X-Reborn-Manifest-Sig"
)

// rebornManifestPubKeyHex is the primary Ed25519 public key (32 bytes hex) used to verify
// /api/manifest responses before applying any update. Additional authorized release signing keys
// can be listed in rebornManifestExtraPubKeysHex and revoked independently.
var rebornManifestPubKeyHex = "4e044bff358a5d2619bd67e8641b17231427f4a73e0f082240ef264e62a253e6"
var rebornManifestExtraPubKeysHex = []string{
	"7c5ddddc30e2bd4f3d379dc0c2e4628c1c9ed91bfd947f258009b0e163f8fc8d",
}

var (
	legacyExeNames     = []string{"DawngateReborn.exe", "Start-Client.exe"}
	legacyOldExeNames  = []string{"DawngateReborn.old.exe", "Start-Client.old.exe"}
	legacyAccountFiles = []string{"Dawngate Reborn-account.json", "DawngateReborn-account.json"}
)

type rebornManifest struct {
	Version string               `json:"version"`
	Files   []rebornManifestFile `json:"files"`
	Retired []string             `json:"retired,omitempty"`
}

type rebornManifestFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type savedRebornAccount struct {
	Account string `json:"account"`
	Token   string `json:"token"`
}

var rebornHTTPClient = &http.Client{Timeout: 15 * time.Second}
var rebornDownloadClient = &http.Client{Timeout: 10 * time.Minute}

func rebornAPIBase(ccfg Config) string {
	raw := strings.TrimRight(strings.TrimSpace(ccfg[RebornAPIKey]), "/")
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && strings.EqualFold(u.Scheme, "http") && strings.EqualFold(u.Host, legacyRebornAPIHost) && (u.Path == "" || u.Path == "/") {
		return defaultRebornAPIBase
	}
	return raw
}

func isLauncherManifestFile(p string) bool {
	if strings.EqualFold(p, rebornExeName) {
		return true
	}
	for _, leg := range legacyExeNames {
		if strings.EqualFold(p, leg) {
			return true
		}
	}
	return false
}

func isLegacyExeBase(base string) bool {
	for _, leg := range legacyExeNames {
		if strings.EqualFold(base, leg) {
			return true
		}
	}
	return false
}

// rebornCleanOld deletes what an earlier update left beside the program. The start right after an update deletes nothing,
// because the program before may still run. The next ordinary start tidies up in one pass.
func rebornCleanOld(dir string) []string {
	if os.Getenv(rebornCleanupEnv) != "" || os.Getenv(UpdatedFromEnv) != "" {
		return nil
	}
	var removed []string
	defaults := []string{
		rebornOldExeName,
		rebornExeName + ".new",
		"Dawngate Reborn Launcher.exe",
		"Dawngate Reborn Launcher.old.exe",
	}
	for _, old := range legacyOldExeNames {
		defaults = append(defaults, old)
	}
	for _, leg := range legacyExeNames {
		defaults = append(defaults, leg+".new")
	}
	// If we are running as Dawngate Reborn.exe, also clean up legacy DawngateReborn.exe / Start-Client.exe if present.
	if cur, err := os.Executable(); err == nil && strings.EqualFold(filepath.Base(cur), rebornExeName) {
		defaults = append(defaults, legacyExeNames...)
	}
	seen := map[string]bool{}
	var all []string
	for _, n := range defaults {
		k := strings.ToLower(n)
		if !seen[k] {
			seen[k] = true
			all = append(all, n)
		}
	}

	for _, name := range all {
		if os.Remove(filepath.Join(dir, name)) == nil {
			removed = append(removed, name)
		}
	}
	return removed
}

// rebornMigrateLegacyExe runs if a previous DawngateReborn.exe or Start-Client.exe updated itself
// to this binary under the old filename. It copies itself to Dawngate Reborn.exe, spawns
// Dawngate Reborn.exe in a fresh console window, and exits. The next ordinary start deletes the
// legacy exes and .old.exe.
func rebornMigrateLegacyExe(o IO, args []string, check, setupOnly, nonInteractive bool) (code int, migrated bool) {
	if check || setupOnly || nonInteractive {
		return 0, false
	}
	running, err := os.Executable()
	if err != nil {
		return 0, false
	}
	if resolved, rerr := filepath.EvalSymlinks(running); rerr == nil {
		running = resolved
	}
	if !isLegacyExeBase(filepath.Base(running)) {
		return 0, false
	}
	target := filepath.Join(o.ExeDir, rebornExeName)
	curSHA, err := sha256File(running)
	if err != nil {
		return 0, false
	}
	dstSHA, derr := sha256File(target)
	if derr != nil || !strings.EqualFold(curSHA, dstSHA) {
		tmp := target + ".new"
		if err := copyFileAtomic(running, tmp); err != nil {
			fmt.Fprintf(o.Out, "  update   could not create %s: %v\n", rebornExeName, err)
			return 0, false
		}
		if err := replaceFile(tmp, target); err != nil {
			_ = os.Remove(tmp)
			fmt.Fprintf(o.Out, "  update   could not install %s: %v\n", rebornExeName, err)
			return 0, false
		}
	}
	fromVer := os.Getenv(UpdatedFromEnv)
	if fromVer == "" {
		fromVer = version.String()
	}
	cleanupFiles := append(append([]string{}, legacyExeNames...), legacyOldExeNames...)
	extraEnv := []string{
		UpdatedFromEnv + "=" + fromVer,
		rebornCleanupEnv + "=" + strings.Join(cleanupFiles, ";"),
	}
	fmt.Fprintf(o.Out, "  update   switching to %s ...\n", rebornExeName)
	if err := startDetachedUpdated(target, args, extraEnv); err != nil {
		fmt.Fprintf(o.Out, "  update   could not launch %s: %v\n", rebornExeName, err)
		return 0, false
	}
	return 0, true
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, cerr := io.Copy(out, in)
	clErr := out.Close()
	if cerr != nil {
		_ = os.Remove(dst)
		return cerr
	}
	if clErr != nil {
		_ = os.Remove(dst)
		return clErr
	}
	return nil
}

func replaceFile(tmp, dst string) error {
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(dst)
		return os.Rename(tmp, dst)
	}
	return nil
}

func verifyRebornManifestSig(raw []byte, sigHex string) error {
	keys := make([]ed25519.PublicKey, 0, 1+len(rebornManifestExtraPubKeysHex))
	if pub, err := hex.DecodeString(strings.TrimSpace(rebornManifestPubKeyHex)); err == nil && len(pub) == ed25519.PublicKeySize {
		keys = append(keys, ed25519.PublicKey(pub))
	}
	for _, khex := range rebornManifestExtraPubKeysHex {
		if pub, err := hex.DecodeString(strings.TrimSpace(khex)); err == nil && len(pub) == ed25519.PublicKeySize {
			keys = append(keys, ed25519.PublicKey(pub))
		}
	}
	if len(keys) == 0 {
		return fmt.Errorf("invalid embedded manifest public key")
	}
	sigHex = strings.TrimSpace(sigHex)
	if sigHex == "" {
		return fmt.Errorf("update manifest is missing signature")
	}
	sig, err := hex.DecodeString(sigHex)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("update manifest has malformed signature")
	}
	for _, pub := range keys {
		if ed25519.Verify(pub, raw, sig) {
			return nil
		}
	}
	return fmt.Errorf("update manifest signature verification failed")
}

func parseSemverTriplet(s string) ([3]int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return [3]int{}, false
	}
	if s[0] == 'v' || s[0] == 'V' {
		s = s[1:]
	}
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

func checkManifestRollback(runningVer, manifestVer string) error {
	cur, okCur := parseSemverTriplet(runningVer)
	next, okNext := parseSemverTriplet(manifestVer)
	if !okCur || !okNext {
		return nil
	}
	for i := 0; i < 3; i++ {
		if next[i] > cur[i] {
			return nil
		}
		if next[i] < cur[i] {
			return fmt.Errorf("refusing rollback from %s to older manifest %s", runningVer, manifestVer)
		}
	}
	return nil
}

func fetchRebornManifestSig(apiBase string) (string, error) {
	req, err := http.NewRequest("GET", apiBase+"/api/manifest.sig", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Dawngate-Reborn/"+version.String())
	resp, err := rebornHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d from %s/api/manifest.sig", resp.StatusCode, apiBase)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func fetchRebornManifest(apiBase string) (*rebornManifest, error) {
	req, err := http.NewRequest("GET", apiBase+"/api/manifest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Dawngate-Reborn/"+version.String())
	resp, err := rebornHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s/api/manifest", resp.StatusCode, apiBase)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	sigHex := strings.TrimSpace(resp.Header.Get(rebornManifestSigHeader))
	if sigHex == "" {
		sigHex, err = fetchRebornManifestSig(apiBase)
		if err != nil {
			return nil, fmt.Errorf("update manifest signature unavailable: %w", err)
		}
	}
	if err := verifyRebornManifestSig(raw, sigHex); err != nil {
		return nil, err
	}
	var m rebornManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if err := checkManifestRollback(version.String(), m.Version); err != nil {
		return nil, err
	}
	return &m, nil
}

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func encodeRelURLPath(relSlash string) string {
	parts := strings.Split(relSlash, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

type downloadProgressWriter struct {
	out     io.Writer
	live    bool
	always  bool
	label   string
	total   int64
	done    int64
	started time.Time
	lastAt  time.Time
	lastPct int64
	shown   bool
}

func (p *downloadProgressWriter) start() {
	p.lastPct = -1
	if p.total <= 0 || (!p.always && p.total < 64<<10) {
		return
	}
	if p.live {
		line := fmt.Sprintf("  %s: 0%% (0.0 / %s)", p.label, mb(p.total))
		fmt.Fprintf(p.out, "\r%-78s", line)
		p.shown = true
		p.lastPct = 0
		p.lastAt = time.Now()
	}
}

func (p *downloadProgressWriter) Write(b []byte) (int, error) {
	n := len(b)
	p.done += int64(n)
	if p.total <= 0 || (!p.always && p.total < 64<<10) {
		return n, nil
	}
	pct := min(p.done*100/p.total, 100)
	now := time.Now()
	if !p.live {
		// Non-TTY fallback: emit clean 10% milestones so progress is always visible.
		step := (pct / 10) * 10
		if step > p.lastPct && (step > 0 || p.done >= p.total) {
			p.lastPct = step
			fmt.Fprintf(p.out, "  %s: %d%% (%s / %s)\n", p.label, pct, mb(p.done), mb(p.total))
		}
		return n, nil
	}
	if pct == p.lastPct && p.done < p.total && now.Sub(p.lastAt) < 250*time.Millisecond {
		return n, nil
	}
	p.lastPct = pct
	p.lastAt = now
	elapsed := now.Sub(p.started).Seconds()
	speed := ""
	if elapsed > 0.25 {
		speed = fmt.Sprintf(", %.1f MB/s", (float64(p.done)/(1<<20))/elapsed)
	}
	line := fmt.Sprintf("  %s: %d%% (%s / %s%s)", p.label, pct, mb(p.done), mb(p.total), speed)
	fmt.Fprintf(p.out, "\r%-78s", line)
	p.shown = true
	return n, nil
}

func (p *downloadProgressWriter) finish() {
	if p.shown {
		if p.total > 0 && p.lastPct < 100 && p.done >= p.total {
			elapsed := time.Since(p.started).Seconds()
			speed := ""
			if elapsed > 0.25 {
				speed = fmt.Sprintf(", %.1f MB/s", (float64(p.done)/(1<<20))/elapsed)
			}
			line := fmt.Sprintf("  %s: 100%% (%s / %s%s)", p.label, mb(p.done), mb(p.total), speed)
			fmt.Fprintf(p.out, "\r%-78s", line)
		}
		fmt.Fprintln(p.out)
		p.shown = false
	}
}

func downloadRebornFile(o IO, apiBase, relSlash, dstPath, wantSHA string, expectedSize int64, progressLabel string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	fileURL := apiBase + "/files/" + encodeRelURLPath(relSlash)
	req, err := http.NewRequest("GET", fileURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Dawngate-Reborn/"+version.String())
	resp, err := rebornDownloadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, relSlash)
	}
	tmp := dstPath + ".reborn.tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	total := expectedSize
	if total <= 0 && resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	pw := &downloadProgressWriter{
		out:     o.Out,
		live:    o.Live,
		always:  strings.HasPrefix(progressLabel, "update"),
		label:   progressLabel,
		total:   total,
		started: time.Now(),
	}
	pw.start()
	_, copyErr := io.Copy(io.MultiWriter(f, h, pw), resp.Body)
	pw.finish()
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if wantSHA != "" && !strings.EqualFold(gotSHA, wantSHA) {
		_ = os.Remove(tmp)
		return fmt.Errorf("SHA-256 mismatch for %s (got %s, want %s)", relSlash, gotSHA[:16], wantSHA[:16])
	}
	if err := replaceFile(tmp, dstPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// rebornSelfUpdate checks the DawngateReborn update server for a newer DawngateReborn.exe
// and replaces the running executable automatically before launching the new binary in a clean console
// so the old executable can exit. The next ordinary start deletes it (.old.exe).
func rebornSelfUpdate(o IO, apiBase string, args []string, check, setupOnly, nonInteractive bool, setting string) (m *rebornManifest, code int, ran bool, err error) {
	on, err := updateCheckSetting(setting)
	if err != nil {
		return nil, 0, false, err
	}
	if from := os.Getenv(UpdatedFromEnv); from != "" {
		fmt.Fprintf(o.Out, "  update   updated launcher from %s to %s\n", from, version.String())
		return nil, 0, false, nil
	}
	if !on {
		return nil, 0, false, nil
	}
	m, ferr := fetchRebornManifest(apiBase)
	if ferr != nil {
		fmt.Fprintf(o.Out, "  update   could not reach update server (%v); continuing\n", shortErr(ferr))
		return nil, 0, false, nil
	}
	if check || setupOnly || os.Getenv("DAWNGATE_GUI_CHILD") == "1" {
		return m, 0, false, nil
	}
	var exeEntry *rebornManifestFile
	for i := range m.Files {
		if strings.EqualFold(m.Files[i].Path, rebornExeName) {
			exeEntry = &m.Files[i]
			break
		}
	}
	if exeEntry == nil {
		return m, 0, false, nil
	}
	running, err := os.Executable()
	if err != nil {
		return m, 0, false, nil
	}
	if resolved, rerr := filepath.EvalSymlinks(running); rerr == nil {
		running = resolved
	}
	curSHA, err := sha256File(running)
	if err != nil || strings.EqualFold(curSHA, exeEntry.SHA256) {
		return m, 0, false, nil
	}
	fmt.Fprintf(o.Out, "  update   downloading %s (%s, %s) ...\n", rebornExeName, m.Version, mb(exeEntry.Size))
	newPath := filepath.Join(o.ExeDir, rebornExeName+".new")
	if err := downloadRebornFile(o, apiBase, exeEntry.Path, newPath, exeEntry.SHA256, exeEntry.Size, "update   "+rebornExeName); err != nil {
		fmt.Fprintf(o.Out, "  update   launcher update failed (%v); continuing with current version\n", err)
		return m, 0, false, nil
	}
	oldPath := filepath.Join(o.ExeDir, rebornOldExeName)
	_ = os.Remove(oldPath)
	if err := os.Rename(running, oldPath); err != nil {
		_ = os.Remove(newPath)
		fmt.Fprintf(o.Out, "  update   could not stage old launcher (%v); continuing\n", err)
		return m, 0, false, nil
	}
	targetExe := filepath.Join(o.ExeDir, rebornExeName)
	if err := replaceFile(newPath, targetExe); err != nil {
		_ = os.Rename(oldPath, running)
		_ = os.Remove(newPath)
		fmt.Fprintf(o.Out, "  update   could not install new launcher (%v); rolled back\n", err)
		return m, 0, false, nil
	}
	fmt.Fprintf(o.Out, "  update   launcher updated to %s; restarting ...\n", m.Version)
	cleanupParts := append([]string{rebornOldExeName}, legacyExeNames...)
	cleanupParts = append(cleanupParts, legacyOldExeNames...)
	cleanupList := strings.Join(cleanupParts, ";")
	if !nonInteractive && o.Interactive {
		extraEnv := []string{
			UpdatedFromEnv + "=" + version.String(),
			rebornCleanupEnv + "=" + cleanupList,
		}
		if serr := startDetachedUpdated(targetExe, args, extraEnv); serr != nil {
			return m, o.fail("Updated %s failed to start: %v\nPlease double-click %s again.", rebornExeName, serr, rebornExeName), true, nil
		}
		return m, 0, true, nil
	}
	exitCode, serr := startUpdated(targetExe, args, version.String())
	if serr != nil {
		return m, o.fail("Updated %s failed to start: %v", rebornExeName, serr), true, nil
	}
	return m, exitCode, true, nil
}

func resolveRebornTarget(exeDir string, l setup.Layout, relSlash string) (string, bool) {
	if relSlash == "" || strings.Contains(relSlash, "\\") || strings.HasPrefix(relSlash, "/") {
		return "", false
	}
	cleaned := path.Clean(relSlash)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", false
		}
	}
	// Map Dawngate-Data/... into the configured layout root so custom folder= works too.
	const dataPrefix = "dawngate-data/"
	if strings.HasPrefix(strings.ToLower(cleaned), dataPrefix) {
		rest := cleaned[len(dataPrefix):]
		target := filepath.Join(l.Root, filepath.FromSlash(rest))
		if r, err := filepath.Rel(l.Root, target); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return "", false
		}
		return target, true
	}
	target := filepath.Join(exeDir, filepath.FromSlash(cleaned))
	if r, err := filepath.Rel(exeDir, target); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", false
	}
	return target, true
}

// rebornSyncClientFiles syncs every custom client/mod file published by the
// DawngateReborn update server into the local client copy and removes any retired files.
func rebornSyncClientFiles(o IO, l setup.Layout, apiBase string, m *rebornManifest, check bool, setting string) error {
	on, err := updateCheckSetting(setting)
	if err != nil || !on {
		return err
	}
	if m == nil {
		m, err = fetchRebornManifest(apiBase)
		if err != nil {
			fmt.Fprintf(o.Out, "  patch    could not reach update server (%v); using local client files\n", shortErr(err))
			return nil
		}
	}
	updated, verified, stale := 0, 0, 0
	allowExe := os.Getenv("DAWNGATE_ALLOW_EXE_UPDATE") == "1"
	for _, f := range m.Files {
		if isLauncherManifestFile(f.Path) {
			if !allowExe || !strings.EqualFold(f.Path, rebornExeName) {
				continue
			}
		}
		dst, ok := resolveRebornTarget(o.ExeDir, l, f.Path)
		if !ok {
			continue
		}
		curSHA, serr := sha256File(dst)
		if serr == nil && strings.EqualFold(curSHA, f.SHA256) {
			verified++
			continue
		}
		short := filepath.Base(dst)
		if check {
			stale++
			fmt.Fprintf(o.Out, "  [STALE]    client mod     %s (update available: %s)\n", short, mb(f.Size))
			continue
		}
		fmt.Fprintf(o.Out, "  patch    updating %s (%s) ...\n", short, mb(f.Size))
		if err := downloadRebornFile(o, apiBase, f.Path, dst, f.SHA256, f.Size, "patch    "+short); err != nil {
			return fmt.Errorf("patching %s failed: %w", f.Path, err)
		}
		updated++
	}
	removed := 0
	for _, rel := range m.Retired {
		if isLauncherManifestFile(rel) {
			continue
		}
		dst, ok := resolveRebornTarget(o.ExeDir, l, rel)
		if !ok {
			continue
		}
		if _, err := os.Stat(dst); err == nil {
			if check {
				stale++
				fmt.Fprintf(o.Out, "  [STALE]    client mod     %s (retired)\n", filepath.Base(dst))
				continue
			}
			if os.Remove(dst) == nil {
				removed++
				fmt.Fprintf(o.Out, "  patch    removed retired %s\n", filepath.Base(dst))
			}
		}
	}
	if check {
		if stale == 0 {
			fmt.Fprintf(o.Out, "  [ok]       client mods    %d file(s) current\n", verified)
		}
		return nil
	}
	if updated == 0 && removed == 0 && verified > 0 {
		fmt.Fprintf(o.Out, "  patch    client mods up to date (%d file(s) verified)\n", verified)
	} else if updated > 0 || removed > 0 {
		fmt.Fprintf(o.Out, "  patch    client patched (%d updated, %d up to date, %d removed)\n", updated, verified, removed)
	}
	return nil
}

// --- Account management in the launcher (create once, change username/password anytime) ---

func rebornAccountPath(exeDir string) string {
	return filepath.Join(exeDir, rebornAccountFile)
}

func rebornMigrateAccountFile(exeDir string) {
	p := rebornAccountPath(exeDir)
	if _, err := os.Stat(p); os.IsNotExist(err) {
		for _, legacy := range legacyAccountFiles {
			leg := filepath.Join(exeDir, legacy)
			if _, lerr := os.Stat(leg); lerr == nil {
				_ = os.Rename(leg, p)
				break
			}
		}
	}
}

// rebornRefreshStalePortraits deletes Documents\Dawngate\portraits.snap when it predates
// Rezen / Spider Lord so Dawngate.exe's native BakePortrait engine re-bakes every shaper
// and skin directly from the live 3D models on next launch.
func rebornRefreshStalePortraits() {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	p := filepath.Join(home, "Documents", "Dawngate", "portraits.snap")
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	if !bytes.Contains(raw, []byte("portraits/Weaver.tga")) || !bytes.Contains(raw, []byte("portraits/Weaver_SpiderLord.tga")) {
		_ = os.Remove(p)
	}
}

func loadSavedRebornAccount(exeDir string) *savedRebornAccount {
	rebornMigrateAccountFile(exeDir)
	p := rebornAccountPath(exeDir)
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var a savedRebornAccount
	if json.Unmarshal(raw, &a) != nil || a.Account == "" || a.Token == "" {
		return nil
	}
	return &a
}

func saveRebornAccount(exeDir string, a savedRebornAccount) error {
	p := rebornAccountPath(exeDir)
	raw, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if err := replaceFile(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	clearRememberedIfDifferent(filepath.Join(exeDir, "Dawngate-Data"), a.Account)
	return nil
}

func clearSavedRebornAccount(exeDir string) {
	_ = os.Remove(rebornAccountPath(exeDir))
	for _, legacy := range legacyAccountFiles {
		_ = os.Remove(filepath.Join(exeDir, legacy))
	}
	clearRememberedPassword(filepath.Join(exeDir, "Dawngate-Data"))
}

type apiAccountResp struct {
	OK      bool   `json:"ok"`
	Name    string `json:"name"`
	Token   string `json:"token"`
	Error   string `json:"error"`
	Created bool   `json:"created"`
}

func rebornAPIRequest(method, fullURL, bearer string, payload any) (int, apiAccountResp, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, apiAccountResp{}, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, fullURL, body)
	if err != nil {
		return 0, apiAccountResp{}, err
	}
	req.Header.Set("User-Agent", "Dawngate-Reborn/"+version.String())
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := rebornHTTPClient.Do(req)
	if err != nil {
		return 0, apiAccountResp{}, err
	}
	defer resp.Body.Close()
	var out apiAccountResp
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
	return resp.StatusCode, out, nil
}

// rebornAccountFlow handles username + password creation (no website needed),
// logging into an existing account, and changing username/password.
func rebornAccountFlow(o IO, in *bufio.Reader, apiBase string) (string, error) {
	saved := loadSavedRebornAccount(o.ExeDir)
	if saved != nil {
		status, resp, err := rebornAPIRequest("GET", apiBase+"/api/account/me", saved.Token, nil)
		switch {
		case err != nil:
			fmt.Fprintf(o.Out, "\n  account  could not verify saved account (%v); continuing as %s\n", shortErr(err), saved.Account)
			return saved.Account, nil
		case status == http.StatusOK && resp.OK:
			if resp.Name != "" && resp.Name != saved.Account {
				saved.Account = resp.Name
				_ = saveRebornAccount(o.ExeDir, *saved)
			}
		default:
			fmt.Fprintln(o.Out, "\n  account  saved session expired (password changed or logged out). Please log in again.")
			clearSavedRebornAccount(o.ExeDir)
			saved = nil
		}
	}

	if saved == nil {
		acct, err := rebornSetupAccount(o, in, apiBase)
		if err != nil {
			return "", err
		}
		saved = acct
	}

	for {
		fmt.Fprintln(o.Out, "")
		fmt.Fprintf(o.Out, "  Logged in as: %s\n", saved.Account)
		choice, err := Prompt(in, o.Out, "  Press Enter to launch Dawngate, or A for account options: ")
		if err != nil {
			return "", err
		}
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "", "p", "play":
			return saved.Account, nil
		case "a", "account", "o", "options":
			next, err := rebornAccountOptions(o, in, apiBase, saved)
			if err != nil {
				return "", err
			}
			saved = next
		default:
			fmt.Fprintln(o.Out, "  Press Enter to play, or type A for account options.")
		}
	}
}

func rebornSetupAccount(o IO, in *bufio.Reader, apiBase string) (*savedRebornAccount, error) {
	fmt.Fprintln(o.Out, "")
	fmt.Fprintln(o.Out, "============================================================")
	fmt.Fprintln(o.Out, "  Dawngate Reborn — Account Setup")
	fmt.Fprintln(o.Out, "============================================================")
	for {
		fmt.Fprintln(o.Out, "  1) Create a new account")
		fmt.Fprintln(o.Out, "  2) Log in to an existing account")
		choice, err := Prompt(in, o.Out, "  Choice [1/2] (Enter = 1): ")
		if err != nil {
			return nil, err
		}
		switch strings.TrimSpace(choice) {
		case "", "1":
			if acct, ok, err := rebornCreateAccount(o, in, apiBase); err != nil {
				return nil, err
			} else if ok {
				return acct, nil
			}
		case "2":
			if acct, ok, err := rebornLoginAccount(o, in, apiBase); err != nil {
				return nil, err
			} else if ok {
				return acct, nil
			}
		default:
			fmt.Fprintln(o.Out, "  Please type 1 or 2.")
		}
	}
}

func rebornCreateAccount(o IO, in *bufio.Reader, apiBase string) (*savedRebornAccount, bool, error) {
	fmt.Fprintln(o.Out, "")
	fmt.Fprintln(o.Out, "  Create your Dawngate Reborn account (leave username blank to go back):")
	for {
		name, err := Prompt(in, o.Out, fmt.Sprintf("    Choose a username (%d-%d letters, digits, . _ - @): ", accounts.MinName, accounts.MaxName))
		if err != nil {
			return nil, false, err
		}
		if name == "" {
			return nil, false, nil
		}
		norm := accounts.NormalizeName(name)
		if accounts.CheckName(norm) != 0 {
			fmt.Fprintf(o.Out, "    Username must be %d-%d characters using letters, digits, and . _ - @ only.\n", accounts.MinName, accounts.MaxName)
			continue
		}
		pw, err := PromptPassword(in, o.Out, "    Choose a password (8-63 characters): ")
		if err != nil {
			return nil, false, err
		}
		if accounts.CheckPassword(pw) != 0 {
			fmt.Fprintf(o.Out, "    Password must be %d-%d characters.\n", accounts.MinPassword, accounts.MaxPassword)
			continue
		}
		pw2, err := PromptPassword(in, o.Out, "    Confirm password: ")
		if err != nil {
			return nil, false, err
		}
		if pw != pw2 {
			fmt.Fprintln(o.Out, "    Passwords did not match. Please try again.")
			continue
		}
		status, resp, err := rebornAPIRequest("POST", apiBase+"/api/account/register", "", map[string]string{
			"name":     name,
			"password": pw,
		})
		if err != nil {
			fmt.Fprintf(o.Out, "    Could not reach server: %v\n", shortErr(err))
			return nil, false, nil
		}
		if (status == http.StatusCreated || status == http.StatusOK) && resp.OK && resp.Token != "" {
			acct := &savedRebornAccount{Account: resp.Name, Token: resp.Token}
			if err := saveRebornAccount(o.ExeDir, *acct); err != nil {
				fmt.Fprintf(o.Out, "    note: could not save %s: %v\n", rebornAccountFile, err)
			}
			fmt.Fprintf(o.Out, "\n  Account %q created!\n", acct.Account)
			fmt.Fprintf(o.Out, "  Use username %q and your password on the in-game login screen.\n", acct.Account)
			return acct, true, nil
		}
		msg := resp.Error
		if msg == "" {
			msg = fmt.Sprintf("registration failed (HTTP %d)", status)
		}
		fmt.Fprintf(o.Out, "    %s\n", msg)
	}
}

func rebornLoginAccount(o IO, in *bufio.Reader, apiBase string) (*savedRebornAccount, bool, error) {
	fmt.Fprintln(o.Out, "")
	fmt.Fprintln(o.Out, "  Log in to an existing Dawngate Reborn account (leave username blank to go back):")
	for {
		name, err := Prompt(in, o.Out, "    Username: ")
		if err != nil {
			return nil, false, err
		}
		if name == "" {
			return nil, false, nil
		}
		pw, err := PromptPassword(in, o.Out, "    Password: ")
		if err != nil {
			return nil, false, err
		}
		status, resp, err := rebornAPIRequest("POST", apiBase+"/api/account/login", "", map[string]string{
			"name":     name,
			"password": pw,
		})
		if err != nil {
			fmt.Fprintf(o.Out, "    Could not reach server: %v\n", shortErr(err))
			return nil, false, nil
		}
		if status == http.StatusOK && resp.OK && resp.Token != "" {
			acct := &savedRebornAccount{Account: resp.Name, Token: resp.Token}
			if err := saveRebornAccount(o.ExeDir, *acct); err != nil {
				fmt.Fprintf(o.Out, "    note: could not save %s: %v\n", rebornAccountFile, err)
			}
			fmt.Fprintf(o.Out, "\n  Logged in as %q!\n", acct.Account)
			return acct, true, nil
		}
		msg := resp.Error
		if msg == "" {
			msg = fmt.Sprintf("login failed (HTTP %d)", status)
		}
		fmt.Fprintf(o.Out, "    %s\n", msg)
	}
}

func rebornAccountOptions(o IO, in *bufio.Reader, apiBase string, cur *savedRebornAccount) (*savedRebornAccount, error) {
	for {
		fmt.Fprintln(o.Out, "")
		fmt.Fprintf(o.Out, "  Account options (%s):\n", cur.Account)
		fmt.Fprintln(o.Out, "    1) Change username")
		fmt.Fprintln(o.Out, "    2) Change password")
		fmt.Fprintln(o.Out, "    3) Switch account / Log out")
		fmt.Fprintln(o.Out, "    Press Enter to go back")
		choice, err := Prompt(in, o.Out, "  Choice: ")
		if err != nil {
			return cur, err
		}
		switch strings.TrimSpace(choice) {
		case "":
			return cur, nil
		case "1":
			updated, err := rebornChangeUsername(o, in, apiBase, cur)
			if err != nil {
				return cur, err
			}
			cur = updated
		case "2":
			updated, err := rebornChangePassword(o, in, apiBase, cur)
			if err != nil {
				return cur, err
			}
			cur = updated
		case "3":
			clearSavedRebornAccount(o.ExeDir)
			return rebornSetupAccount(o, in, apiBase)
		default:
			fmt.Fprintln(o.Out, "  Please type 1, 2, 3, or press Enter.")
		}
	}
}

func rebornChangeUsername(o IO, in *bufio.Reader, apiBase string, cur *savedRebornAccount) (*savedRebornAccount, error) {
	fmt.Fprintln(o.Out, "")
	fmt.Fprintf(o.Out, "  Change username for %s (leave blank to cancel):\n", cur.Account)
	newName, err := Prompt(in, o.Out, fmt.Sprintf("    New username (%d-%d letters, digits, . _ - @): ", accounts.MinName, accounts.MaxName))
	if err != nil {
		return cur, err
	}
	if newName == "" {
		return cur, nil
	}
	norm := accounts.NormalizeName(newName)
	if accounts.CheckName(norm) != 0 {
		fmt.Fprintf(o.Out, "    Username must be %d-%d characters using letters, digits, and . _ - @ only.\n", accounts.MinName, accounts.MaxName)
		return cur, nil
	}
	status, resp, err := rebornAPIRequest("POST", apiBase+"/api/account/username", cur.Token, map[string]string{
		"new_name": norm,
	})
	if err != nil {
		fmt.Fprintf(o.Out, "    Could not reach server: %v\n", shortErr(err))
		return cur, nil
	}
	if status == http.StatusOK && resp.OK && resp.Token != "" {
		updated := &savedRebornAccount{Account: resp.Name, Token: resp.Token}
		if updated.Account == "" {
			updated.Account = norm
		}
		if err := saveRebornAccount(o.ExeDir, *updated); err != nil {
			fmt.Fprintf(o.Out, "    note: could not save %s: %v\n", rebornAccountFile, err)
		}
		updateRememberedAccount(filepath.Join(o.ExeDir, "Dawngate-Data"), updated.Account)
		fmt.Fprintf(o.Out, "  Username updated to %q! Use %q on the in-game login screen.\n", updated.Account, updated.Account)
		return updated, nil
	}
	msg := resp.Error
	if msg == "" {
		msg = fmt.Sprintf("username change failed (HTTP %d)", status)
	}
	fmt.Fprintf(o.Out, "    %s\n", msg)
	return cur, nil
}

func rebornChangePassword(o IO, in *bufio.Reader, apiBase string, cur *savedRebornAccount) (*savedRebornAccount, error) {
	fmt.Fprintln(o.Out, "")
	fmt.Fprintf(o.Out, "  Change password for %s (leave blank to cancel):\n", cur.Account)
	pw, err := PromptPassword(in, o.Out, "    New password (8-63 characters): ")
	if err != nil {
		return cur, err
	}
	if pw == "" {
		return cur, nil
	}
	if accounts.CheckPassword(pw) != 0 {
		fmt.Fprintf(o.Out, "    Password must be %d-%d characters.\n", accounts.MinPassword, accounts.MaxPassword)
		return cur, nil
	}
	pw2, err := PromptPassword(in, o.Out, "    Confirm new password: ")
	if err != nil {
		return cur, err
	}
	if pw != pw2 {
		fmt.Fprintln(o.Out, "    Passwords did not match.")
		return cur, nil
	}
	status, resp, err := rebornAPIRequest("POST", apiBase+"/api/account/password", cur.Token, map[string]string{
		"new_password": pw,
	})
	if err != nil {
		fmt.Fprintf(o.Out, "    Could not reach server: %v\n", shortErr(err))
		return cur, nil
	}
	if status == http.StatusOK && resp.OK && resp.Token != "" {
		updated := &savedRebornAccount{Account: resp.Name, Token: resp.Token}
		if updated.Account == "" {
			updated.Account = cur.Account
		}
		if err := saveRebornAccount(o.ExeDir, *updated); err != nil {
			fmt.Fprintf(o.Out, "    note: could not save %s: %v\n", rebornAccountFile, err)
		}
		updateRememberedPassword(filepath.Join(o.ExeDir, "Dawngate-Data"), updated.Account, pw)
		fmt.Fprintln(o.Out, "  Password updated! You can now log in from any PC with your new password.")
		return updated, nil
	}
	msg := resp.Error
	if msg == "" {
		msg = fmt.Sprintf("password change failed (HTTP %d)", status)
	}
	fmt.Fprintf(o.Out, "    %s\n", msg)
	return cur, nil
}
