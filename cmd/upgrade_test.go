package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFetchLatestVersion(t *testing.T) {
	repo := createTestRepo(t, "0.2.0")
	got, err := fetchLatestVersion("file://" + repo)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "0.2.0" {
		t.Errorf("expected 0.2.0, got %q", got)
	}
}

func TestFetchLatestVersion_MissingFile(t *testing.T) {
	repo := createTestRepo(t, "")
	_, err := fetchLatestVersion("file://" + repo)
	if err == nil {
		t.Fatal("expected error when the repository has no VERSION file")
	}
}

func TestFetchLatestVersion_Invalid(t *testing.T) {
	repo := createTestRepo(t, "not-semver")
	_, err := fetchLatestVersion("file://" + repo)
	if err == nil {
		t.Fatal("expected error for a VERSION file that is not semver")
	}
}

func TestUpgrade_AlreadyUpToDate(t *testing.T) {
	repo := createTestRepo(t, "0.2.0")

	oldRepo := repoURL
	repoURL = "file://" + repo
	defer func() { repoURL = oldRepo }()

	oldVersion := version
	version = "0.2.0"
	defer func() { version = oldVersion }()

	out, errOut, _ := setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err != nil {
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
	if strings.Contains(output, "Current version") {
		t.Errorf("expected no standalone current version line, got: %s", output)
	}
	if !strings.HasPrefix(output, "\n✓") {
		t.Errorf("expected a blank line before the first step, got: %q", output)
	}
	if !strings.HasSuffix(output, "\n\n") {
		t.Errorf("expected a blank line after the last line, got: %q", output)
	}
}

func TestUpgrade_MissingGit(t *testing.T) {
	oldPath := os.Getenv("PATH")
	os.Setenv("PATH", "/nonexistent")
	defer os.Setenv("PATH", oldPath)

	out, _, _ := setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err == nil {
		t.Fatal("expected error when git is missing")
	}
	if !strings.Contains(err.Error(), "git is required") {
		t.Errorf("expected 'git is required' error, got: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output before prerequisite check, got: %s", out.String())
	}
}

func TestUpgrade_MissingGo(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	gitDir := filepath.Dir(gitPath)

	oldPath := os.Getenv("PATH")
	os.Setenv("PATH", gitDir)
	defer os.Setenv("PATH", oldPath)

	err = runUpgrade(nil, nil)
	if err == nil {
		t.Fatal("expected error when go is missing")
	}
	if !strings.Contains(err.Error(), "go is required") {
		t.Errorf("expected 'go is required' error, got: %v", err)
	}
}

func TestUpgrade_Success(t *testing.T) {
	repo := createTestRepo(t, "0.2.0")

	oldRepo := repoURL
	repoURL = "file://" + repo
	defer func() { repoURL = oldRepo }()

	oldVersion := version
	version = "0.1.0"
	defer func() { version = oldVersion }()

	// Create a fake destination binary
	dest := filepath.Join(t.TempDir(), "passman")
	if err := os.WriteFile(dest, []byte("old binary"), 0755); err != nil {
		t.Fatal(err)
	}
	oldUpgradeDest := upgradeDestPath
	upgradeDestPath = dest
	defer func() { upgradeDestPath = oldUpgradeDest }()

	out, errOut, _ := setupTestApp(t, "")
	err := runUpgrade(nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v\nstderr: %s", err, errOut.String())
	}

	output := out.String()
	if !strings.Contains(output, "Checking for new versions...") {
		t.Errorf("expected checking message in output, got: %s", output)
	}

	// The new version comes from the cloned repository's VERSION file
	if !strings.Contains(output, "Updating from 0.1.0 to 0.2.0") {
		t.Errorf("expected 'Updating from 0.1.0 to 0.2.0' message, got: %s", output)
	}
	if !strings.Contains(output, "Done.") {
		t.Errorf("expected 'Done.' message, got: %s", output)
	}
	if strings.Contains(output, "\033[") || strings.Contains(output, "⠋") {
		t.Errorf("expected no spinner or ANSI codes without a terminal, got: %q", output)
	}

	// Verify the binary was replaced
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) == "old binary" {
		t.Error("expected binary to be replaced")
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

func createTestRepo(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	run := func(name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v failed: %v\n%s", name, args, err, out)
		}
	}
	run("git", "init")
	run("git", "config", "user.email", "test@test.com")
	run("git", "config", "user.name", "Test")

	// Ensure branch is named master so clone --branch master works
	currentBranch, err := exec.Command("git", "-C", repo, "branch", "--show-current").Output()
	if err == nil && strings.TrimSpace(string(currentBranch)) != "master" {
		run("git", "branch", "-m", "master")
	}

	// Create a simple Go module so `go build` works
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module test\n\ngo 1.25\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nfunc main(){}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if version != "" {
		if err := os.WriteFile(filepath.Join(repo, "VERSION"), []byte(version+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run("git", "add", ".")
	run("git", "commit", "-m", "init")
	return repo
}
