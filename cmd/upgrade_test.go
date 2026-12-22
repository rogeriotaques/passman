package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rogerio/passman/internal/release"
)

// fakeRelease serves a GitHub "latest release" response and its assets.
type fakeRelease struct {
	tag       string
	assets    map[string][]byte
	downloads atomic.Int32
}

func (f *fakeRelease) serve(t *testing.T) {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			rel := releaseInfo{TagName: f.tag}
			for name := range f.assets {
				rel.Assets = append(rel.Assets, releaseAsset{Name: name, URL: srv.URL + "/download/" + name})
			}
			json.NewEncoder(w).Encode(rel)
			return
		}
		data, ok := f.assets[strings.TrimPrefix(r.URL.Path, "/download/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		f.downloads.Add(1)
		w.Write(data)
	}))
	t.Cleanup(srv.Close)

	oldURL, oldKey := releaseAPIURL, releasePublicKey
	releaseAPIURL = srv.URL + "/latest"
	t.Cleanup(func() { releaseAPIURL, releasePublicKey = oldURL, oldKey })
}

// newSignedRelease builds a release for ver with a binary for this platform,
// signed checksums, and installs the matching test public key.
func newSignedRelease(t *testing.T, ver string, binary []byte) *fakeRelease {
	t.Helper()
	pub, seed, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	name := release.AssetName(ver, runtime.GOOS, runtime.GOARCH)
	sum := sha256.Sum256(binary)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	sig, err := release.Sign(seed, sums)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRelease{tag: "v" + ver, assets: map[string][]byte{
		name:                  binary,
		release.ChecksumsFile: sums,
		release.SignatureFile: []byte(sig + "\n"),
	}}
	f.serve(t)
	releasePublicKey = pub
	return f
}

func setUpgradeVersion(t *testing.T, v string) {
	t.Helper()
	old := version
	version = v
	t.Cleanup(func() { version = old })
}

func fakeInstalledBinary(t *testing.T) string {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "passman")
	if err := os.WriteFile(dest, []byte("old binary"), 0755); err != nil {
		t.Fatal(err)
	}
	old := upgradeDestPath
	upgradeDestPath = dest
	t.Cleanup(func() { upgradeDestPath = old })
	return dest
}

func assertUnchanged(t *testing.T, dest string) {
	t.Helper()
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "old binary" {
		t.Errorf("expected binary to stay unchanged, got %q", data)
	}
	entries, _ := os.ReadDir(filepath.Dir(dest))
	if len(entries) != 1 {
		t.Errorf("expected no leftover temp files, got %d entries", len(entries))
	}
}

func TestUpgrade_AlreadyUpToDate(t *testing.T) {
	f := newSignedRelease(t, "0.2.0", []byte("new binary"))
	setUpgradeVersion(t, "0.2.0")
	dest := fakeInstalledBinary(t)

	out, errOut, _ := setupTestApp(t, "")
	if err := runUpgrade(nil, nil); err != nil {
		t.Fatalf("unexpected error: %v\nstderr: %s", err, errOut.String())
	}
	output := out.String()
	if !strings.Contains(output, "Checking for new versions...") {
		t.Errorf("expected 'Checking for new versions...' in output, got: %s", output)
	}
	if !strings.Contains(output, "Passman is up to date.") {
		t.Errorf("expected 'Passman is up to date.' in output, got: %s", output)
	}
	if strings.Contains(output, "\033[") || strings.Contains(output, "⠋") {
		t.Errorf("expected no spinner or ANSI codes without a terminal, got: %q", output)
	}
	if !strings.HasPrefix(output, "\n✓") {
		t.Errorf("expected a blank line before the first step, got: %q", output)
	}
	if !strings.HasSuffix(output, "\n\n") {
		t.Errorf("expected a blank line after the last line, got: %q", output)
	}
	if n := f.downloads.Load(); n != 0 {
		t.Errorf("expected no asset downloads, got %d", n)
	}
	assertUnchanged(t, dest)
}

func TestUpgrade_NeverDowngrades(t *testing.T) {
	for _, installed := range []string{"0.10.0", "1.0.0", "0.2.1"} {
		t.Run(installed, func(t *testing.T) {
			f := newSignedRelease(t, "0.2.0", []byte("older binary"))
			setUpgradeVersion(t, installed)
			dest := fakeInstalledBinary(t)

			out, _, _ := setupTestApp(t, "")
			if err := runUpgrade(nil, nil); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			want := "Passman " + installed + " is newer than the latest release (0.2.0)."
			if !strings.Contains(out.String(), want) {
				t.Errorf("expected %q, got: %s", want, out.String())
			}
			if n := f.downloads.Load(); n != 0 {
				t.Errorf("expected no asset downloads, got %d", n)
			}
			assertUnchanged(t, dest)
		})
	}
}

func TestUpgrade_Success(t *testing.T) {
	newSignedRelease(t, "0.10.0", []byte("new binary"))
	setUpgradeVersion(t, "0.9.0")
	dest := fakeInstalledBinary(t)

	out, errOut, _ := setupTestApp(t, "")
	if err := runUpgrade(nil, nil); err != nil {
		t.Fatalf("unexpected error: %v\nstderr: %s", err, errOut.String())
	}
	output := out.String()
	if !strings.Contains(output, "Updating from 0.9.0 to 0.10.0") {
		t.Errorf("expected 'Updating from 0.9.0 to 0.10.0' message, got: %s", output)
	}
	if !strings.Contains(output, "Done.") {
		t.Errorf("expected 'Done.' message, got: %s", output)
	}

	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new binary" {
		t.Errorf("expected binary to be replaced, got %q", data)
	}
	info, _ := os.Stat(dest)
	if info.Mode().Perm() != 0755 {
		t.Errorf("expected mode 0755, got %v", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(dest))
	if len(entries) != 1 {
		t.Errorf("expected no leftover temp files, got %d entries", len(entries))
	}
}

func TestUpgrade_RejectsChecksumMismatch(t *testing.T) {
	f := newSignedRelease(t, "0.2.0", []byte("new binary"))
	f.assets[release.AssetName("0.2.0", runtime.GOOS, runtime.GOARCH)] = []byte("tampered binary")
	setUpgradeVersion(t, "0.1.0")
	dest := fakeInstalledBinary(t)

	out, _, _ := setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got: %v", err)
	}
	if !strings.Contains(out.String(), "✗ Updating from 0.1.0 to 0.2.0") {
		t.Errorf("expected failed update step, got: %s", out.String())
	}
	assertUnchanged(t, dest)
}

func TestUpgrade_RejectsTamperedChecksums(t *testing.T) {
	f := newSignedRelease(t, "0.2.0", []byte("new binary"))
	name := release.AssetName("0.2.0", runtime.GOOS, runtime.GOARCH)
	evil := sha256.Sum256([]byte("evil binary"))
	f.assets[name] = []byte("evil binary")
	f.assets[release.ChecksumsFile] = []byte(hex.EncodeToString(evil[:]) + "  " + name + "\n")
	setUpgradeVersion(t, "0.1.0")
	dest := fakeInstalledBinary(t)

	setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "signature verification") {
		t.Fatalf("expected signature verification error, got: %v", err)
	}
	assertUnchanged(t, dest)
}

func TestUpgrade_RejectsSignatureFromOtherKey(t *testing.T) {
	newSignedRelease(t, "0.2.0", []byte("new binary"))
	otherPub, _, _ := release.GenerateKey()
	releasePublicKey = otherPub
	setUpgradeVersion(t, "0.1.0")
	dest := fakeInstalledBinary(t)

	setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "signature verification") {
		t.Fatalf("expected signature verification error, got: %v", err)
	}
	assertUnchanged(t, dest)
}

func TestUpgrade_RejectsReplayedOlderRelease(t *testing.T) {
	// A genuine, signed 0.2.0 release relabelled as v0.3.0: the signed
	// checksums only cover 0.2.0 asset names.
	f := newSignedRelease(t, "0.2.0", []byte("old release binary"))
	f.tag = "v0.3.0"
	old := release.AssetName("0.2.0", runtime.GOOS, runtime.GOARCH)
	f.assets[release.AssetName("0.3.0", runtime.GOOS, runtime.GOARCH)] = f.assets[old]
	setUpgradeVersion(t, "0.1.0")
	dest := fakeInstalledBinary(t)

	setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "do not list") {
		t.Fatalf("expected unlisted asset error, got: %v", err)
	}
	assertUnchanged(t, dest)
}

func TestUpgrade_AssetsNotUploadedYet(t *testing.T) {
	f := &fakeRelease{tag: "v0.2.0", assets: map[string][]byte{}}
	f.serve(t)
	setUpgradeVersion(t, "0.1.0")
	dest := fakeInstalledBinary(t)

	setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "try again") {
		t.Fatalf("expected 'try again' error, got: %v", err)
	}
	assertUnchanged(t, dest)
}

func TestUpgrade_NoBuildForPlatform(t *testing.T) {
	f := newSignedRelease(t, "0.2.0", []byte("new binary"))
	delete(f.assets, release.AssetName("0.2.0", runtime.GOOS, runtime.GOARCH))
	setUpgradeVersion(t, "0.1.0")
	dest := fakeInstalledBinary(t)

	setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "no build for "+runtime.GOOS+"/"+runtime.GOARCH) {
		t.Fatalf("expected missing platform error, got: %v", err)
	}
	assertUnchanged(t, dest)
}

func TestUpgrade_InvalidReleaseTag(t *testing.T) {
	f := &fakeRelease{tag: "latest-build", assets: map[string][]byte{}}
	f.serve(t)
	setUpgradeVersion(t, "0.1.0")

	out, _, _ := setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "latest-build") {
		t.Fatalf("expected invalid tag error, got: %v", err)
	}
	if !strings.Contains(out.String(), "✗ Checking for new versions...") {
		t.Errorf("expected failed check step, got: %s", out.String())
	}
}

func TestUpgrade_APIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer srv.Close()
	old := releaseAPIURL
	releaseAPIURL = srv.URL
	defer func() { releaseAPIURL = old }()
	setUpgradeVersion(t, "0.1.0")

	setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected HTTP 403 error, got: %v", err)
	}
}

func TestUpgrade_DevBuildRefuses(t *testing.T) {
	setUpgradeVersion(t, "dev")

	out, _, _ := setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "not a release version") {
		t.Fatalf("expected dev build error, got: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output, got: %s", out.String())
	}
}

func TestDownload_RejectsOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(bytes.Repeat([]byte("x"), 11))
	}))
	defer srv.Close()
	if _, err := download(srv.URL, 10, ""); err == nil {
		t.Fatal("expected oversized response to fail")
	}
	if data, err := download(srv.URL, 11, ""); err != nil || len(data) != 11 {
		t.Fatalf("expected 11 bytes, got %d (%v)", len(data), err)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.0+build.1", "1.0.0+build.2", 0},
		{"0.10.0", "0.9.0", 1},
		{"0.9.0", "0.10.0", -1},
		{"2.0.0", "1.99.99", 1},
		{"1.0.1", "1.0.0", 1},
		{"1.0.0", "1.0.0-rc.1", 1},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-alpha.beta", "1.0.0-beta", -1},
		{"1.0.0-beta.2", "1.0.0-beta.11", -1},
		{"1.0.0-rc.1", "1.0.0-beta.11", 1},
		{"99999999999999999999.0.0", "1.0.0", 1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestProgress_SpinnerAnimatesAndCompletes(t *testing.T) {
	oldInterval := spinnerInterval
	spinnerInterval = time.Millisecond
	defer func() { spinnerInterval = oldInterval }()

	var out bytes.Buffer
	p := newProgress(&out, true, true)
	step := p.start("Working...")
	time.Sleep(5 * time.Millisecond)
	step.finish()
	p.line("Idle.")

	output := out.String()
	if !strings.Contains(output, "⠋") && !strings.Contains(output, "⠙") && !strings.Contains(output, "⠹") {
		t.Errorf("expected spinner frames, got: %q", output)
	}
	if !strings.Contains(output, "\033[36m") {
		t.Errorf("expected colored spinner, got: %q", output)
	}
	if !strings.Contains(output, "\r\033[2K") {
		t.Errorf("expected spinner line to be cleared, got: %q", output)
	}
	if !strings.Contains(output, "\033[32m✓\033[0m Working...") {
		t.Errorf("expected completed step, got: %q", output)
	}
	if !strings.Contains(output, "\033[2m│\033[0m") {
		t.Errorf("expected dim step separator, got: %q", output)
	}
}

func TestProgress_NoColorKeepsGlyphs(t *testing.T) {
	var out bytes.Buffer
	p := newProgress(&out, false, false)
	p.line("One.")
	p.line("Two.")
	p.end()

	want := "\n✓ One.\n│\n✓ Two.\n\n"
	if out.String() != want {
		t.Errorf("expected %q, got %q", want, out.String())
	}
}

func TestProgress_FailClearsSpinnerLine(t *testing.T) {
	var out bytes.Buffer
	p := newProgress(&out, true, false)
	step := p.start("Working...")
	step.fail()

	output := out.String()
	if !strings.Contains(output, "✗ Working...\n") {
		t.Errorf("expected failed step, got: %q", output)
	}
}

func stubRestartAgent(t *testing.T, fn func(sock, sshSock, sshVault string) error) {
	t.Helper()
	orig := restartAgent
	restartAgent = fn
	t.Cleanup(func() { restartAgent = orig })
}

func TestUpgrade_RestartsRunningAgent(t *testing.T) {
	newSignedRelease(t, "0.10.0", []byte("new binary"))
	setUpgradeVersion(t, "0.9.0")
	fakeInstalledBinary(t)
	out, errOut, _ := setupTestApp(t, "")
	app.SocketPath = testSocketPath(t)
	app.SSHSocketPath = app.SocketPath + ".ssh"
	app.SSHUnlockVault = "/vaults/default/vault.enc"
	app.AutoStartAgent = true
	srv := startTestAgent(t, app.SocketPath)
	defer srv.Stop()

	var got []string
	stubRestartAgent(t, func(sock, sshSock, sshVault string) error {
		got = []string{sock, sshSock, sshVault}
		return nil
	})

	if err := runUpgrade(nil, nil); err != nil {
		t.Fatalf("unexpected error: %v\nstderr: %s", err, errOut.String())
	}
	want := []string{app.SocketPath, app.SSHSocketPath, app.SSHUnlockVault}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("restart got %v, want %v", got, want)
	}
	if !strings.Contains(out.String(), "Restarting the passman agent") {
		t.Errorf("expected the restart step, got: %s", out.String())
	}
}

func TestUpgrade_NoAgentRunningNothingToRestart(t *testing.T) {
	newSignedRelease(t, "0.10.0", []byte("new binary"))
	setUpgradeVersion(t, "0.9.0")
	fakeInstalledBinary(t)
	out, _, _ := setupTestApp(t, "")
	app.SocketPath = testSocketPath(t)
	app.AutoStartAgent = true
	stubRestartAgent(t, func(string, string, string) error {
		t.Error("no agent runs, nothing to restart")
		return nil
	})

	if err := runUpgrade(nil, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Restarting") {
		t.Errorf("unexpected restart step: %s", out.String())
	}
}

func TestUpgrade_AgentRestartFailureIsReported(t *testing.T) {
	newSignedRelease(t, "0.10.0", []byte("new binary"))
	setUpgradeVersion(t, "0.9.0")
	dest := fakeInstalledBinary(t)
	setupTestApp(t, "")
	app.SocketPath = testSocketPath(t)
	app.AutoStartAgent = true
	srv := startTestAgent(t, app.SocketPath)
	defer srv.Stop()
	stubRestartAgent(t, func(string, string, string) error { return errors.New("boom") })

	err := runUpgrade(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "upgraded") {
		t.Fatalf("expected the restart failure, got %v", err)
	}
	if data, _ := os.ReadFile(dest); string(data) != "new binary" {
		t.Error("the binary is still upgraded")
	}
}
