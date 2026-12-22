package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/rogerio/passman/internal/agent"
	"github.com/rogerio/passman/internal/release"
	"github.com/spf13/cobra"
)

var releaseAPIURL = "https://api.github.com/repos/rogeriotaques/passman/releases/latest"

// overridable in tests
var (
	releasePublicKey = release.PublicKey
	httpClient       = &http.Client{Timeout: 5 * time.Minute}
	upgradeDestPath  = ""
	// restartAgent replaces the running agent with the freshly installed
	// binary, whatever version the agent reports.
	restartAgent = func(sock, sshSock, sshVault string) error {
		return agent.EnsureAgent(sock, sshSock, sshVault, func(string) bool { return true })
	}
)

const (
	maxReleaseInfoSize = 1 << 20
	maxChecksumsSize   = 64 << 10
	maxSignatureSize   = 1 << 10
	maxBinarySize      = 200 << 20
)

type releaseInfo struct {
	TagName string         `json:"tag_name"`
	Assets  []releaseAsset `json:"assets"`
}

type releaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

var upgradeCmd = &cobra.Command{
	Use:   "upgrade",
	Short: "Upgrade passman to the latest version",
	Long: `Downloads the latest GitHub release for this platform, verifies its signed
checksum, and replaces the current binary. Never installs an older version.`,
	Example: `  passman upgrade`,
	RunE:    runUpgrade,
}

func runUpgrade(cmd *cobra.Command, args []string) error {
	if err := validateVersion(version); err != nil {
		return fmt.Errorf("this build (%s) is not a release version and cannot be upgraded", version)
	}

	interactive := app.Interactive && os.Getenv("TERM") != "dumb"
	color := interactive && os.Getenv("NO_COLOR") == ""
	ui := newProgress(app.Out, interactive, color)

	check := ui.start("Checking for new versions...")
	rel, latest, err := fetchLatestRelease()
	if err != nil {
		check.fail()
		ui.end()
		return fmt.Errorf("failed to check latest version: %w", err)
	}
	check.finish()

	switch compareVersions(latest, version) {
	case 0:
		ui.line("Passman is up to date.")
		ui.end()
		return nil
	case -1:
		ui.line(fmt.Sprintf("Passman %s is newer than the latest release (%s).", version, latest))
		ui.end()
		return nil
	}

	update := ui.start(fmt.Sprintf("Updating from %s to %s", version, latest))
	if err := installRelease(rel, latest); err != nil {
		update.fail()
		ui.end()
		return err
	}
	update.finish()

	// The running agent is still the old binary and would keep serving SSH
	// with the old code until it exits.
	if app.AutoStartAgent && app.SocketPath != "" && agent.NewClient(app.SocketPath).Ping() {
		restart := ui.start("Restarting the passman agent")
		if err := restartAgent(app.SocketPath, app.SSHSocketPath, app.SSHUnlockVault); err != nil {
			restart.fail()
			ui.end()
			return fmt.Errorf("passman was upgraded, but the agent could not be restarted: %w (run `passman lock`, then stop the `passman _agent` process)", err)
		}
		restart.finish()
	}

	ui.line("Done.")
	ui.end()
	return nil
}

func fetchLatestRelease() (*releaseInfo, string, error) {
	data, err := download(releaseAPIURL, maxReleaseInfoSize, "application/vnd.github+json")
	if err != nil {
		return nil, "", err
	}
	var rel releaseInfo
	if err := json.Unmarshal(data, &rel); err != nil {
		return nil, "", fmt.Errorf("invalid release data: %w", err)
	}
	latest := strings.TrimPrefix(rel.TagName, "v")
	if err := validateVersion(latest); err != nil {
		return nil, "", fmt.Errorf("latest release tag %q: %w", rel.TagName, err)
	}
	return &rel, latest, nil
}

// installRelease downloads the binary for this platform, checks it against the
// signed checksums, and atomically replaces the current executable.
func installRelease(rel *releaseInfo, ver string) error {
	urls := map[string]string{}
	for _, a := range rel.Assets {
		urls[a.Name] = a.URL
	}
	name := release.AssetName(ver, runtime.GOOS, runtime.GOARCH)
	for _, n := range []string{release.ChecksumsFile, release.SignatureFile} {
		if urls[n] == "" {
			return fmt.Errorf("release %s has no %s yet; it may still be building, try again in a few minutes", rel.TagName, n)
		}
	}
	if urls[name] == "" {
		return fmt.Errorf("release %s has no build for %s/%s", rel.TagName, runtime.GOOS, runtime.GOARCH)
	}

	sums, err := download(urls[release.ChecksumsFile], maxChecksumsSize, "")
	if err != nil {
		return fmt.Errorf("failed to download checksums: %w", err)
	}
	sig, err := download(urls[release.SignatureFile], maxSignatureSize, "")
	if err != nil {
		return fmt.Errorf("failed to download signature: %w", err)
	}
	if err := release.Verify(releasePublicKey, sums, sig); err != nil {
		return fmt.Errorf("release checksums failed signature verification: %w", err)
	}
	parsed, err := release.ParseChecksums(sums)
	if err != nil {
		return fmt.Errorf("invalid checksums: %w", err)
	}
	want, ok := parsed[name]
	if !ok {
		return fmt.Errorf("signed checksums do not list %s", name)
	}

	dest := upgradeDestPath
	if dest == "" {
		if dest, err = os.Executable(); err == nil {
			dest, err = filepath.EvalSymlinks(dest)
		}
		if err != nil {
			return fmt.Errorf("failed to locate current binary: %w", err)
		}
	}
	return replaceBinary(urls[name], want, dest)
}

// replaceBinary streams the download into a temp file next to dst (same
// filesystem, so the final rename is atomic) and installs it only when its
// SHA-256 matches want.
func replaceBinary(url, want, dst string) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".passman-upgrade-*")
	if err != nil {
		return fmt.Errorf("failed to replace current binary: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	h := sha256.New()
	err = downloadTo(io.MultiWriter(tmp, h), url, maxBinarySize, "")
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("failed to download new version: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch for downloaded binary (expected %s, got %s)", want, got)
	}
	if err := os.Chmod(tmpName, 0755); err != nil {
		return fmt.Errorf("failed to replace current binary: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return fmt.Errorf("failed to replace current binary: %w", err)
	}
	return nil
}

func download(url string, limit int64, accept string) ([]byte, error) {
	var buf bytes.Buffer
	if err := downloadTo(&buf, url, limit, accept); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func downloadTo(w io.Writer, url string, limit int64, accept string) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "passman/"+version)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("GET %s: response larger than %d bytes", url, limit)
	}
	return nil
}

func init() {
	rootCmd.AddCommand(upgradeCmd)
}
