package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

var repoURL = "https://github.com/rogeriotaques/passman.git"

// override in tests to avoid replacing the test binary
var upgradeDestPath = ""

var upgradeCmd = &cobra.Command{
	Use:     "upgrade",
	Short:   "Upgrade passman to the latest version",
	Long:    `Clones the repository, compiles the latest version, and replaces the current binary.`,
	Example: `  passman upgrade`,
	RunE:    runUpgrade,
}

func runUpgrade(cmd *cobra.Command, args []string) error {
	if _, err := exec.LookPath("git"); err != nil {
		return fmt.Errorf("git is required but not found in PATH")
	}
	if _, err := exec.LookPath("go"); err != nil {
		return fmt.Errorf("go is required but not found in PATH")
	}

	interactive := app.Interactive && os.Getenv("TERM") != "dumb"
	color := interactive && os.Getenv("NO_COLOR") == ""
	ui := newProgress(app.Out, interactive, color)

	check := ui.start("Checking for new versions...")
	latestVersion, err := fetchLatestVersion(repoURL)
	if err != nil {
		check.fail()
		ui.end()
		return fmt.Errorf("failed to check latest version: %w", err)
	}
	if latestVersion == "" {
		check.fail()
		ui.end()
		return fmt.Errorf("could not determine latest version")
	}
	check.finish()

	if version == latestVersion {
		ui.line("Passman is up to date.")
		ui.end()
		return nil
	}

	update := ui.start(fmt.Sprintf("Updating from %s to %s", version, latestVersion))
	if err := performUpgrade(); err != nil {
		update.fail()
		ui.end()
		return err
	}
	update.finish()

	ui.line("Done.")
	ui.end()
	return nil
}

func performUpgrade() error {
	tempDir, err := os.MkdirTemp("", "passman-upgrade-*")
	if err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer os.RemoveAll(tempDir)

	cloneDir := filepath.Join(tempDir, "passman")

	c := exec.Command("git", "clone", "--depth", "1", "--branch", "master", repoURL, cloneDir)
	out, err := c.CombinedOutput()
	if err != nil {
		return commandError("failed to clone repository", err, out)
	}

	newBinary := filepath.Join(tempDir, "passman-new")
	build := exec.Command("go", "build", "-o", newBinary, ".")
	build.Dir = cloneDir
	build.Env = append(os.Environ(), "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	out, err = build.CombinedOutput()
	if err != nil {
		return commandError("failed to build new version", err, out)
	}

	dest := upgradeDestPath
	if dest == "" {
		dest, err = os.Executable()
		if err != nil {
			return fmt.Errorf("failed to locate current binary: %w", err)
		}
	}

	if err := replaceBinary(newBinary, dest); err != nil {
		return fmt.Errorf("failed to replace current binary: %w", err)
	}
	return nil
}

func commandError(prefix string, err error, output []byte) error {
	msg := strings.TrimSpace(string(output))
	if msg == "" {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return fmt.Errorf("%s: %w\n%s", prefix, err, msg)
}

func fetchLatestVersion(repo string) (string, error) {
	// Shallow clone master to temp dir to read the VERSION file
	tmpDir, err := os.MkdirTemp("", "passman-check-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	cloneDir := filepath.Join(tmpDir, "passman")
	clone := exec.Command("git", "clone", "--depth", "1", "--branch", "master", repo, cloneDir)
	out, err := clone.CombinedOutput()
	if err != nil {
		return "", commandError("clone repository", err, out)
	}

	data, err := os.ReadFile(filepath.Join(cloneDir, "VERSION"))
	if err != nil {
		return "", fmt.Errorf("read VERSION: %w", err)
	}

	latest := strings.TrimSpace(string(data))
	if err := validateVersion(latest); err != nil {
		return "", err
	}
	return latest, nil
}

func replaceBinary(src, dst string) error {
	// Try direct rename first (works when on same filesystem)
	if err := os.Rename(src, dst); err == nil {
		return nil
	}

	// Cross-device fallback: copy to temp file in dst dir, then rename
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}

	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".passman-upgrade-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if err := os.Chmod(tmpName, 0755); err != nil {
		return err
	}

	return os.Rename(tmpName, dst)
}

func init() {
	rootCmd.AddCommand(upgradeCmd)
}
