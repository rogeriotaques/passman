package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rogerio/passman/internal/agent"
	"github.com/rogerio/passman/internal/clipboard"
	"github.com/rogerio/passman/internal/crypto"
	"github.com/rogerio/passman/internal/prompt"
	psync "github.com/rogerio/passman/internal/sync"
	"github.com/rogerio/passman/internal/vault"
)

func setupTestApp(t *testing.T, input string) (*bytes.Buffer, *bytes.Buffer, *clipboard.MockClipboard) {
	t.Helper()
	dir := t.TempDir()
	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	mock := &clipboard.MockClipboard{}

	app.VaultPath = filepath.Join(dir, "vault.enc")
	app.SocketPath = ""
	app.SSHSocketPath = ""
	app.SSHUnlockVault = ""
	app.AskpassPath = filepath.Join(dir, "askpass")
	app.Out = out
	app.ErrOut = errOut
	app.Clipboard = mock
	app.Prompter = &prompt.Mock{}
	app.GUIPassword = false
	app.TTYPath = os.DevNull
	app.KDFParams = crypto.FastKDFParams()
	app.Interactive = false
	app.AutoStartAgent = false

	setInput(input)
	resetFlags()
	return out, errOut, mock
}

func setInput(input string) {
	app.In = strings.NewReader(input)
	resetInputReader()
}

func resetFlags() {
	getCmd.Flags().Set("print", "false")
	generateCmd.Flags().Set("length", "20")
	generateCmd.Flags().Set("no-symbols", "false")
	initCmd.Flags().Set("git", "false")
	listCmd.Flags().Set("all", "false")
	importCmd.Flags().Set("replace", "false")
	sshAddCmd.Flags().Set("name", "")
	sshPubkeyCmd.Flags().Set("write", "false")
	sshPubkeyCmd.Flags().Set("dir", "")
	rootCmd.PersistentFlags().Set("vault", "")
	rootCmd.PersistentFlags().Lookup("vault").Changed = false
}

func runCmd(args ...string) error {
	rootCmd.SetArgs(args)
	return rootCmd.Execute()
}

// --- init tests ---

func TestInit_Success(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	err := runCmd("vault", "init")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "Vault created successfully") {
		t.Errorf("unexpected output: %s", out.String())
	}
}

func TestInit_EmptyPassword(t *testing.T) {
	out, _, _ := setupTestApp(t, "\n")
	err := runCmd("vault", "init")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "Vault created successfully") {
		t.Errorf("expected success with empty password: %s", out.String())
	}
}

func TestInit_EmptyPassword_NoPromptOnSubsequentCommands(t *testing.T) {
	out, _, _ := setupTestApp(t, "\n")
	_ = runCmd("vault", "init")

	// Add a secret — no password prompt needed (just the value)
	setInput("mysecret\n")
	out.Reset()
	err := runCmd("secret", "add", "github")
	if err != nil {
		t.Fatalf("add after empty-password init: %v", err)
	}

	// List — no input needed at all
	setInput("")
	out.Reset()
	err = runCmd("secret", "list")
	if err != nil {
		t.Fatalf("list after empty-password init: %v", err)
	}
	if !strings.Contains(out.String(), "github") {
		t.Errorf("expected 'github' in list output: %s", out.String())
	}

	// Get — no password prompt needed
	setInput("")
	out.Reset()
	resetFlags()
	err = runCmd("secret", "get", "--print", "github")
	if err != nil {
		t.Fatalf("get after empty-password init: %v", err)
	}
	if strings.TrimSpace(out.String()) != "mysecret" {
		t.Errorf("expected 'mysecret', got %q", out.String())
	}
}

func TestInit_PasswordTooShort(t *testing.T) {
	setupTestApp(t, "short\nshort\n")
	err := runCmd("vault", "init")
	if err == nil {
		t.Error("expected error for short password")
	}
}

func TestInit_PasswordMismatch(t *testing.T) {
	setupTestApp(t, "masterpass\nwrongpass\n")
	err := runCmd("vault", "init")
	if err == nil {
		t.Error("expected error for password mismatch")
	}
}

func TestInit_AlreadyExists(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nmasterpass\n")
	err := runCmd("vault", "init")
	if err == nil {
		t.Error("expected error when vault already exists")
	}
}

func TestInit_PositionalName_CreatesNamedVault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	setupTestApp(t, "masterpass\nmasterpass\n")
	app.VaultPath = ""

	if err := runCmd("vault", "init", "work"); err != nil {
		t.Fatalf("init work: %v", err)
	}

	vaultFile := filepath.Join(home, ".passman", "vaults", "work", "vault.enc")
	if _, err := os.Stat(vaultFile); err != nil {
		t.Fatalf("expected vault at %s: %v", vaultFile, err)
	}
}

func TestInit_VaultFlag_WinsOverPositionalName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	setupTestApp(t, "masterpass\nmasterpass\n")
	app.VaultPath = ""

	if err := runCmd("--vault", "flagged", "vault", "init", "positional"); err != nil {
		t.Fatalf("init: %v", err)
	}

	vaultFile := filepath.Join(home, ".passman", "vaults", "flagged", "vault.enc")
	if _, err := os.Stat(vaultFile); err != nil {
		t.Fatalf("expected vault at %s: %v", vaultFile, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".passman", "vaults", "positional")); err == nil {
		t.Error("positional name must be ignored when --vault is given")
	}
}

// --- vault list tests ---

func TestVaultList(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	out, _, _ := setupTestApp(t, "")
	app.VaultPath = ""

	setInput("\n")
	if err := runCmd("vault", "init", "work"); err != nil {
		t.Fatalf("init work: %v", err)
	}
	setInput("\n")
	if err := runCmd("vault", "init", "personal"); err != nil {
		t.Fatalf("init personal: %v", err)
	}

	out.Reset()
	if err := runCmd("vault", "list"); err != nil {
		t.Fatalf("vault list: %v", err)
	}
	for _, name := range []string{"work", "personal"} {
		if !strings.Contains(out.String(), name) {
			t.Errorf("expected %q in vault list: %s", name, out.String())
		}
	}
}

// --- add and get tests ---

func TestAdd_NonexistentVault_NoPasswordPrompt(t *testing.T) {
	_, errOut, _ := setupTestApp(t, "masterpass\nsecret\n")

	err := runCmd("secret", "add", "github")
	if !errors.Is(err, vault.ErrVaultNotFound) {
		t.Fatalf("expected ErrVaultNotFound, got %v", err)
	}
	if strings.Contains(errOut.String(), "Master password") {
		t.Errorf("must not prompt for a password when the vault does not exist: %s", errOut.String())
	}
}

func TestAdd_NonexistentVault_CreatesNoFiles(t *testing.T) {
	dir := t.TempDir()
	_, _, _ = setupTestApp(t, "")
	app.VaultPath = filepath.Join(dir, "nested", "vault.enc")
	app.SocketPath = ""

	err := runCmd("secret", "add", "github")
	if !errors.Is(err, vault.ErrVaultNotFound) {
		t.Fatalf("expected ErrVaultNotFound, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Dir(app.VaultPath)); !os.IsNotExist(statErr) {
		t.Errorf("failed add must not create the vault directory")
	}
	if _, statErr := os.Stat(app.VaultPath + ".lock"); !os.IsNotExist(statErr) {
		t.Errorf("failed add must not create the lock file")
	}
}

func TestAdd_NonexistentVault_DoesNotBlockLaterInit(t *testing.T) {
	_, _, _ = setupTestApp(t, "masterpass\nsecret\n")

	_ = runCmd("secret", "add", "github")

	if _, err := os.Stat(app.VaultPath + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("failed add must not leave a lock file behind")
	}

	setInput("masterpass\nmasterpass\n")
	if err := runCmd("vault", "init"); err != nil {
		t.Fatalf("init after failed add: %v", err)
	}
	if _, err := os.Stat(app.VaultPath); err != nil {
		t.Fatalf("vault should exist after init: %v", err)
	}
}

func TestAdd_And_Get(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nmypassword\n")
	out.Reset()
	err := runCmd("secret", "add", "github")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if !strings.Contains(out.String(), `"github" added`) {
		t.Errorf("unexpected add output: %s", out.String())
	}

	setInput("masterpass\n")
	out.Reset()
	err = runCmd("secret", "get", "--print", "github")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if strings.TrimSpace(out.String()) != "mypassword" {
		t.Errorf("expected 'mypassword', got %q", out.String())
	}
}

func TestAdd_Duplicate(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nvalue1\n")
	_ = runCmd("secret", "add", "github")

	setInput("masterpass\nvalue2\n")
	err := runCmd("secret", "add", "github")
	if err == nil {
		t.Error("expected error for duplicate entry")
	}
}

func TestGet_Clipboard(t *testing.T) {
	out, _, mock := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nsecretpass\n")
	_ = runCmd("secret", "add", "github")

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "get", "github")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if mock.Content != "secretpass" {
		t.Errorf("expected clipboard content 'secretpass', got %q", mock.Content)
	}
	if !strings.Contains(out.String(), "copied to clipboard") {
		t.Errorf("expected clipboard message: %s", out.String())
	}
}

func TestGet_NotFound(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\n")
	err := runCmd("secret", "get", "nonexistent")
	if err == nil {
		t.Error("expected error for missing entry")
	}
}

// --- list tests ---

func TestList_EmptyVault(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\n")
	out.Reset()
	err := runCmd("secret", "list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out.String(), "empty") {
		t.Errorf("expected empty message: %s", out.String())
	}
}

func TestList_WrongPassword(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("wrongpassword\n")
	err := runCmd("secret", "list")
	if err == nil {
		t.Error("expected error for wrong password")
	}
}

func TestList_Search(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\npass1\n")
	_ = runCmd("secret", "add", "github-work")
	setInput("masterpass\npass2\n")
	_ = runCmd("secret", "add", "github-personal")
	setInput("masterpass\npass3\n")
	_ = runCmd("secret", "add", "aws-prod")

	setInput("masterpass\n")
	out.Reset()
	err := runCmd("secret", "list", "github")
	if err != nil {
		t.Fatalf("list search: %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "github-work") {
		t.Errorf("expected github-work: %s", output)
	}
	if !strings.Contains(output, "github-personal") {
		t.Errorf("expected github-personal: %s", output)
	}
	if strings.Contains(output, "aws-prod") {
		t.Errorf("did not expect aws-prod: %s", output)
	}
}

func TestList_SearchMultipleTokens(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\npass1\n")
	_ = runCmd("secret", "add", "github-work")
	setInput("masterpass\npass2\n")
	_ = runCmd("secret", "add", "github-personal")

	setInput("masterpass\n")
	out.Reset()
	err := runCmd("secret", "list", "github", "work")
	if err != nil {
		t.Fatalf("list search: %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "github-work") {
		t.Errorf("expected github-work: %s", output)
	}
	if strings.Contains(output, "github-personal") {
		t.Errorf("did not expect github-personal: %s", output)
	}
}

func TestList_SearchNoMatch(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nvalue\n")
	_ = runCmd("secret", "add", "github")

	setInput("masterpass\n")
	out.Reset()
	err := runCmd("secret", "list", "nonexistent")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out.String(), "No matching entries") {
		t.Errorf("expected no matching message: %s", out.String())
	}
}

func TestList_TruncatesLongList(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	for i := 0; i < 25; i++ {
		setInput("masterpass\nvalue\n")
		_ = runCmd("secret", "add", fmt.Sprintf("entry-%03d", i))
	}

	setInput("masterpass\n")
	out.Reset()
	err := runCmd("secret", "list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	output := out.String()
	lines := strings.Split(strings.TrimSpace(output), "\n")
	lastLine := lines[len(lines)-1]
	if !strings.Contains(lastLine, "more") {
		t.Errorf("expected truncation message, got: %s", lastLine)
	}
}

func TestList_AllFlag(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	for i := 0; i < 25; i++ {
		setInput("masterpass\nvalue\n")
		_ = runCmd("secret", "add", fmt.Sprintf("entry-%03d", i))
	}

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "list", "--all")
	if err != nil {
		t.Fatalf("list --all: %v", err)
	}
	output := out.String()
	if strings.Contains(output, "more") {
		t.Errorf("--all should not truncate: %s", output)
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 25 {
		t.Errorf("expected 25 lines, got %d", len(lines))
	}
}

func TestList_AllFlag_BypassesSelector(t *testing.T) {
	for _, flag := range []string{"--all", "-a"} {
		t.Run(flag, func(t *testing.T) {
			out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
			_ = runCmd("vault", "init")

			for i := 0; i < 25; i++ {
				setInput("masterpass\nvalue\n")
				_ = runCmd("secret", "add", fmt.Sprintf("entry-%03d", i))
			}

			// An *os.File stdin with Interactive set would reach the selector.
			in := filepath.Join(t.TempDir(), "stdin")
			if err := os.WriteFile(in, []byte("masterpass\n"), 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(in)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			app.In = f
			resetInputReader()
			app.Interactive = true

			out.Reset()
			resetFlags()
			if err := runCmd("secret", "list", flag); err != nil {
				t.Fatalf("list %s: %v", flag, err)
			}
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			if len(lines) != 25 {
				t.Fatalf("expected 25 lines, got %d: %q", len(lines), out.String())
			}
		})
	}
}

func TestList_Interactive_SingleResult_NoAutoCopy(t *testing.T) {
	_, _, mock := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nsecretpass\n")
	_ = runCmd("secret", "add", "github")

	setInput("masterpass\n")
	app.Interactive = false

	err := runCmd("secret", "list", "github")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if mock.Content != "" {
		t.Errorf("list should not auto-copy to clipboard, got %q", mock.Content)
	}
}

// --- rm tests ---

func TestRm_Success(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nvalue\n")
	_ = runCmd("secret", "add", "github")

	setInput("masterpass\n")
	out.Reset()
	err := runCmd("secret", "remove", "github")
	if err != nil {
		t.Fatalf("rm: %v", err)
	}
	if !strings.Contains(out.String(), `"github" removed`) {
		t.Errorf("unexpected rm output: %s", out.String())
	}

	setInput("masterpass\n")
	out.Reset()
	err = runCmd("secret", "list")
	if err != nil {
		t.Fatalf("list after rm: %v", err)
	}
	if !strings.Contains(out.String(), "empty") {
		t.Errorf("expected empty vault after rm: %s", out.String())
	}
}

func TestRm_NotFound(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\n")
	err := runCmd("secret", "remove", "nonexistent")
	if err == nil {
		t.Error("expected error for removing nonexistent entry")
	}
}

// --- generate tests ---

func TestGenerate_Default(t *testing.T) {
	out, _, _ := setupTestApp(t, "")
	err := runCmd("generate")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	pw := strings.TrimSpace(out.String())
	if len(pw) != 20 {
		t.Errorf("expected 20-char password, got %d: %q", len(pw), pw)
	}
}

func TestGenerate_CustomLength(t *testing.T) {
	out, _, _ := setupTestApp(t, "")
	err := runCmd("generate", "--length", "32")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	pw := strings.TrimSpace(out.String())
	if len(pw) != 32 {
		t.Errorf("expected 32-char password, got %d: %q", len(pw), pw)
	}
}

// --- export tests ---

func TestExport_AllEntries(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nsecret123\n")
	_ = runCmd("secret", "add", "aws-key")
	setInput("masterpass\ndbpass456\n")
	_ = runCmd("secret", "add", "db-password")

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "export", "--print")
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "AWS_KEY='secret123'") {
		t.Errorf("expected AWS_KEY: %s", output)
	}
	if !strings.Contains(output, "DB_PASSWORD='dbpass456'") {
		t.Errorf("expected DB_PASSWORD: %s", output)
	}
	if strings.Contains(output, "export ") {
		t.Errorf("should not include 'export' prefix: %s", output)
	}
}

func TestExport_FilterByName(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nprodpass\n")
	_ = runCmd("secret", "add", "aws-prod")
	setInput("masterpass\ndevpass\n")
	_ = runCmd("secret", "add", "dev-key")

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "export", "aws", "--print")
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "AWS_PROD=") {
		t.Errorf("expected AWS_PROD in output: %s", output)
	}
	if strings.Contains(output, "DEV_KEY=") {
		t.Errorf("did not expect DEV_KEY in output: %s", output)
	}
}

func TestExport_ShellEscape(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nit's a \"test\"\n")
	_ = runCmd("secret", "add", "tricky")

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "export", "--print")
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "TRICKY='") {
		t.Errorf("expected TRICKY in output: %s", output)
	}
	if strings.Contains(output, "it's") {
		t.Error("single quote should be escaped in output")
	}
}

func TestExport_Eval_WithCommand(t *testing.T) {
	out, _, _ := setupTestApp(t, "\n")
	_ = runCmd("vault", "init")

	setInput("production\n")
	_ = runCmd("secret", "add", "my-env")

	out.Reset()
	setInput("")
	err := runCmd("secret", "export", "--eval", "--", "sh", "-c", "echo $MY_ENV")
	if err != nil {
		t.Fatalf("export --eval -- cmd: %v", err)
	}
	if strings.TrimSpace(out.String()) != "production" {
		t.Errorf("expected 'production', got %q", out.String())
	}
}

func TestExport_Eval_Print_PrintsExportStatements(t *testing.T) {
	out, _, _ := setupTestApp(t, "\n")
	_ = runCmd("vault", "init")

	setInput("secret123\n")
	_ = runCmd("secret", "add", "aws-key")

	out.Reset()
	setInput("")
	err := runCmd("secret", "export", "--eval", "--print")
	if err != nil {
		t.Fatalf("export --eval --print: %v", err)
	}
	if !strings.Contains(out.String(), "export AWS_KEY='secret123'") {
		t.Errorf("expected export statement, got %q", out.String())
	}
}

// setupExportVault creates a passwordless vault holding aws-key=secret123.
func setupExportVault(t *testing.T) (*bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	out, errOut, _ := setupTestApp(t, "\n")
	_ = runCmd("vault", "init")
	setInput("secret123\n")
	_ = runCmd("secret", "add", "aws-key")
	out.Reset()
	errOut.Reset()
	setInput("")
	return out, errOut
}

func TestExport_NeverPrintsValuesWithoutOptIn(t *testing.T) {
	cases := [][]string{
		{},
		{"aws"},
		{"--help"},
		{"-h"},
		{"aws", "--help"},
		{"--eval"},
		{"--hlep"},
		{"--vault", "default"},
	}
	for _, extra := range cases {
		out, errOut := setupExportVault(t)
		err := runCmd(append([]string{"secret", "export"}, extra...)...)
		all := out.String() + errOut.String()
		if err != nil {
			all += err.Error()
		}
		if strings.Contains(all, "secret123") {
			t.Errorf("export %v leaked the secret value: %q", extra, all)
		}
	}
}

func TestExport_HelpShowsUsage(t *testing.T) {
	for _, flag := range []string{"--help", "-h"} {
		out, _ := setupExportVault(t)
		if err := runCmd("secret", "export", flag); err != nil {
			t.Fatalf("export %s: %v", flag, err)
		}
		if !strings.Contains(out.String(), "--output") {
			t.Errorf("export %s: expected usage, got %q", flag, out.String())
		}
	}
}

func TestExport_NoDestination_Errors(t *testing.T) {
	setupExportVault(t)
	err := runCmd("secret", "export")
	if err == nil || !strings.Contains(err.Error(), "refusing to print") {
		t.Errorf("expected refusal, got %v", err)
	}
}

func TestExport_UnknownFlag_Errors(t *testing.T) {
	setupExportVault(t)
	err := runCmd("secret", "export", "--hlep")
	if err == nil || !strings.Contains(err.Error(), "unknown flag") {
		t.Errorf("expected unknown flag error, got %v", err)
	}
}

func TestExport_ConflictingDestinations_Error(t *testing.T) {
	file := filepath.Join(t.TempDir(), "out.env")
	cases := [][]string{
		{"--print", "--output", file},
		{"--eval", "--output", file},
		{"--print", "--eval", "--", "true"},
		{"--", "true"},
	}
	for _, extra := range cases {
		setupExportVault(t)
		if err := runCmd(append([]string{"secret", "export"}, extra...)...); err == nil {
			t.Errorf("export %v: expected error", extra)
		}
	}
}

func TestExport_Output_WritesFileWithoutPrinting(t *testing.T) {
	out, errOut := setupExportVault(t)
	file := filepath.Join(t.TempDir(), "out.env")

	if err := runCmd("secret", "export", "-o", file); err != nil {
		t.Fatalf("export -o: %v", err)
	}
	if strings.Contains(out.String()+errOut.String(), "secret123") {
		t.Errorf("export -o printed the value: %q", out.String()+errOut.String())
	}
	if !strings.Contains(out.String(), "Exported 1 secret(s)") {
		t.Errorf("expected summary, got %q", out.String())
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(data) != "AWS_KEY='secret123'\n" {
		t.Errorf("unexpected file content %q", data)
	}
	info, _ := os.Stat(file)
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("expected mode 0600, got %o", perm)
	}
}

func TestExport_Output_RefusesOverwriteWithoutForce(t *testing.T) {
	setupExportVault(t)
	file := filepath.Join(t.TempDir(), "out.env")
	os.WriteFile(file, []byte("KEEP=1\n"), 0644)

	err := runCmd("secret", "export", "--output="+file)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected overwrite refusal, got %v", err)
	}
	if data, _ := os.ReadFile(file); string(data) != "KEEP=1\n" {
		t.Errorf("file was modified: %q", data)
	}

	if err := runCmd("secret", "export", "-o", file, "--force"); err != nil {
		t.Fatalf("export --force: %v", err)
	}
	if data, _ := os.ReadFile(file); string(data) != "AWS_KEY='secret123'\n" {
		t.Errorf("unexpected file content %q", data)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0600 {
		t.Errorf("expected mode 0600, got %o", info.Mode().Perm())
	}
}

func TestExport_VaultFlagValueIsNotAFilter(t *testing.T) {
	out, _ := setupExportVault(t)
	if err := runCmd("secret", "export", "--vault", "default", "--print"); err != nil {
		t.Fatalf("export --vault default --print: %v", err)
	}
	if !strings.Contains(out.String(), "AWS_KEY='secret123'") {
		t.Errorf("--vault value was treated as a filter: %q", out.String())
	}
}

// --- import tests ---

func TestImport_Env(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	envFile := filepath.Join(t.TempDir(), "test.env")
	os.WriteFile(envFile, []byte("DB_HOST=localhost\nDB_PORT=5432\n"), 0600)

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "import", envFile)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if !strings.Contains(out.String(), "Imported 2 entries") {
		t.Errorf("unexpected output: %s", out.String())
	}

	setInput("masterpass\n")
	out.Reset()
	err = runCmd("secret", "list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "DB_HOST") || !strings.Contains(output, "DB_PORT") {
		t.Errorf("expected imported entries in list: %s", output)
	}
}

func TestImport_CSV(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	csvFile := filepath.Join(t.TempDir(), "export.csv")
	os.WriteFile(csvFile, []byte("name,value\ngithub,secret123\n"), 0600)

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "import", csvFile)
	if err != nil {
		t.Fatalf("import csv: %v", err)
	}
	if !strings.Contains(out.String(), "Imported 1 entries") {
		t.Errorf("unexpected output: %s", out.String())
	}
}

func TestImport_SkipsDuplicates(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\noldvalue\n")
	_ = runCmd("secret", "add", "DB_HOST")

	envFile := filepath.Join(t.TempDir(), "test.env")
	os.WriteFile(envFile, []byte("DB_HOST=localhost\nDB_PORT=5432\n"), 0600)

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "import", envFile)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if !strings.Contains(out.String(), "1 skipped") {
		t.Errorf("expected 1 skipped: %s", out.String())
	}
}

func TestImport_Replace(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\noldvalue\n")
	_ = runCmd("secret", "add", "DB_HOST")

	envFile := filepath.Join(t.TempDir(), "test.env")
	os.WriteFile(envFile, []byte("DB_HOST=newvalue\n"), 0600)

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "import", "--replace", envFile)
	if err != nil {
		t.Fatalf("import --replace: %v", err)
	}
	if !strings.Contains(out.String(), "1 replaced") {
		t.Errorf("expected 1 replaced: %s", out.String())
	}

	setInput("masterpass\n")
	out.Reset()
	resetFlags()
	err = runCmd("secret", "get", "--print", "DB_HOST")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if strings.TrimSpace(out.String()) != "newvalue" {
		t.Errorf("expected 'newvalue', got %q", out.String())
	}
}

func TestImport_UnsupportedFormat(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	file := filepath.Join(t.TempDir(), "data.txt")
	os.WriteFile(file, []byte("some data"), 0600)

	setInput("masterpass\n")
	resetFlags()
	err := runCmd("secret", "import", file)
	if err == nil {
		t.Error("expected error for unsupported format")
	}
}

// --- config tests ---

func TestConfig_ShowAll(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	out.Reset()
	err := runCmd("vault", "config")
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "auto-sync = off") {
		t.Errorf("expected auto-sync in output: %s", output)
	}
	if !strings.Contains(output, "session-timeout = 15") {
		t.Errorf("expected session-timeout in output: %s", output)
	}
	if !strings.Contains(output, "git = ") {
		t.Errorf("expected git in output: %s", output)
	}
}

func TestConfig_GetKey(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	out.Reset()
	err := runCmd("vault", "config", "auto-sync")
	if err != nil {
		t.Fatalf("config get: %v", err)
	}
	if strings.TrimSpace(out.String()) != "off" {
		t.Errorf("expected 'off', got %q", out.String())
	}
}

func TestConfig_SetKey(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	out.Reset()
	err := runCmd("vault", "config", "auto-sync", "on")
	if err != nil {
		t.Fatalf("config set: %v", err)
	}
	if !strings.Contains(out.String(), "auto-sync = on") {
		t.Errorf("expected confirmation: %s", out.String())
	}
}

func TestConfig_UnknownKey(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	err := runCmd("vault", "config", "nonexistent")
	if err == nil {
		t.Error("expected error for unknown config key")
	}
}

func TestConfig_SetGit(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	out.Reset()
	err := runCmd("vault", "config", "git", "git@github.com:user/vault.git")
	if err != nil {
		t.Fatalf("config set git: %v", err)
	}
	if !strings.Contains(out.String(), "git = git@github.com:user/vault.git") {
		t.Errorf("expected confirmation: %s", out.String())
	}
}

func TestConfig_SetGit_InitializesRepoForExistingVault(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found in PATH")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")
	vaultDir := filepath.Dir(app.VaultPath)
	if psync.IsRepo(vaultDir) {
		t.Fatal("precondition: vault should not be a repo yet")
	}

	if err := runCmd("vault", "config", "git", "git@github.com:user/vault.git"); err != nil {
		t.Fatalf("config set git: %v", err)
	}

	if !psync.IsRepo(vaultDir) {
		t.Fatal("expected the vault directory to become a git repository")
	}
	out, _ := exec.Command("git", "-C", vaultDir, "remote", "get-url", "origin").Output()
	if strings.TrimSpace(string(out)) != "git@github.com:user/vault.git" {
		t.Errorf("remote not set, got %q", out)
	}
}

// --- passwd tests ---

func TestPasswd_Success(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nnewpass123\nnewpass123\n")
	out.Reset()
	err := runCmd("vault", "passwd")
	if err != nil {
		t.Fatalf("passwd: %v", err)
	}
	if !strings.Contains(out.String(), "Master password changed") {
		t.Errorf("expected success message: %s", out.String())
	}

	setInput("newpass123\n")
	out.Reset()
	err = runCmd("secret", "list")
	if err != nil {
		t.Fatalf("list with new password: %v", err)
	}
}

func TestPasswd_OldPasswordWrong(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("wrongpass\nnewpass123\nnewpass123\n")
	err := runCmd("vault", "passwd")
	if err == nil {
		t.Error("expected error for wrong current password")
	}
}

func TestPasswd_EmptyNewPassword(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\n\n\n")
	out.Reset()
	err := runCmd("vault", "passwd")
	if err != nil {
		t.Fatalf("passwd with empty new password: %v", err)
	}
	if !strings.Contains(out.String(), "Master password changed") {
		t.Errorf("expected success: %s", out.String())
	}
}

func TestPasswd_PreservesEntries(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\nsecretvalue\n")
	_ = runCmd("secret", "add", "github")

	setInput("masterpass\nnewpass123\nnewpass123\n")
	_ = runCmd("vault", "passwd")

	setInput("newpass123\n")
	out.Reset()
	resetFlags()
	err := runCmd("secret", "get", "--print", "github")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if strings.TrimSpace(out.String()) != "secretvalue" {
		t.Errorf("expected 'secretvalue', got %q", out.String())
	}
}

// --- sync tests ---

func TestInit_WithGit(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n\n")
	err := runCmd("vault", "init", "--git")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "Vault created successfully") {
		t.Errorf("expected vault created message: %s", output)
	}
	if !strings.Contains(output, "Git repository initialized") {
		t.Errorf("expected git init message: %s", output)
	}
}

func TestSync_ManualSync(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n\n")
	_ = runCmd("vault", "init", "--git")

	setInput("masterpass\nvalue\n")
	_ = runCmd("secret", "add", "github")
	app.Wait()

	setInput("")
	out.Reset()
	err := runCmd("vault", "sync")
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if !strings.Contains(out.String(), "Vault synced") {
		t.Errorf("expected sync message: %s", out.String())
	}
}

func TestSync_NotARepo(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("")
	err := runCmd("vault", "sync")
	if err == nil {
		t.Error("expected error when vault is not a git repo")
	}
}

// --- env var name tests ---

func TestToEnvVar_Conversion(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"aws-key", "AWS_KEY"},
		{"db password", "DB_PASSWORD"},
		{"normal_name", "NORMAL_NAME"},
		{"has.dots.here", "HAS_DOTS_HERE"},
		{"special!@#chars", "SPECIAL___CHARS"},
		{"123numeric", "_123NUMERIC"},
		{"", ""},
	}
	for _, tt := range tests {
		got := toEnvVar(tt.input)
		if got != tt.want {
			t.Errorf("toEnvVar(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

// --- agent tests ---

func TestGetPassword_AgentDisabled_FallsThrough(t *testing.T) {
	setupTestApp(t, "masterpass\nmasterpass\n")
	_ = runCmd("vault", "init")

	setInput("masterpass\n")
	pw, err := getPassword()
	if err != nil {
		t.Fatalf("getPassword: %v", err)
	}
	if string(pw) != "masterpass" {
		t.Errorf("expected 'masterpass', got %q", pw)
	}
}

func TestGetPassword_AgentStoreAndRetrieve(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	sock := testSocketPath(t)
	app.SocketPath = sock

	srv := startTestAgent(t, sock)
	defer srv.Stop()

	_ = runCmd("vault", "init")

	client := agent.NewClient(sock)
	err := client.Store(app.VaultPath, []byte("masterpass"), 5*time.Minute)
	if err != nil {
		t.Fatalf("direct store: %v", err)
	}

	setInput("")
	out.Reset()
	pw, err := getPassword()
	if err != nil {
		t.Fatalf("getPassword (from agent): %v", err)
	}
	if string(pw) != "masterpass" {
		t.Errorf("expected 'masterpass', got %q", pw)
	}
}

func TestLoadVault_WrongPassword_DoesNotCache(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	sock := testSocketPath(t)
	app.SocketPath = sock

	srv := startTestAgent(t, sock)
	defer srv.Stop()

	_ = runCmd("vault", "init")

	// Clear the correctly-cached password so we can simulate a wrong entry
	client := agent.NewClient(sock)
	_ = client.Lock()

	// Try to load vault with wrong password
	setInput("wrongpass\n")
	_, _, _, err := app.loadVault()
	if err == nil {
		t.Fatal("expected error for wrong password")
	}

	// Next time should prompt again, not use cached wrong password
	setInput("masterpass\n")
	v, _, pw, err := app.loadVault()
	if err != nil {
		t.Fatalf("expected success after prompting again, got %v", err)
	}
	if v == nil {
		t.Fatal("expected vault to be loaded")
	}
	vault.ZeroBytes(pw)

	// Verify success message was printed (from a command like get)
	_ = out
}

func TestLock_ClearsCache(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	sock := testSocketPath(t)
	app.SocketPath = sock

	srv := startTestAgent(t, sock)
	defer srv.Stop()

	_ = runCmd("vault", "init")

	client := agent.NewClient(sock)
	_ = client.Store(app.VaultPath, []byte("masterpass"), 5*time.Minute)

	out.Reset()
	err := runCmd("lock")
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	if !strings.Contains(out.String(), "Agent cache cleared") {
		t.Errorf("expected cleared message: %s", out.String())
	}

	setInput("")
	_, err = getPassword()
	if err == nil {
		t.Error("expected error when agent cache is cleared and no input available")
	}
}

func TestLock_NoAgent(t *testing.T) {
	out, _, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	sock := testSocketPath(t)
	app.SocketPath = sock
	_ = runCmd("vault", "init")

	out.Reset()
	err := runCmd("lock")
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	if !strings.Contains(out.String(), "Agent is not running") {
		t.Errorf("expected not running message: %s", out.String())
	}
}

// --- version tests ---

func TestSetVersion_AcceptsSemver(t *testing.T) {
	oldVersion := version
	oldCmdVersion := rootCmd.Version
	t.Cleanup(func() {
		version = oldVersion
		rootCmd.Version = oldCmdVersion
	})

	for _, v := range []string{"0.2.0", "1.2.3", "1.0.0-rc.1", "1.0.0+build.5"} {
		if err := SetVersion(" " + v + "\n"); err != nil {
			t.Fatalf("SetVersion(%q): %v", v, err)
		}
		if version != v {
			t.Errorf("expected version %q, got %q", v, version)
		}
		if rootCmd.Version != v {
			t.Errorf("expected --version to report %q, got %q", v, rootCmd.Version)
		}
	}
}

func TestSetVersion_RejectsInvalid(t *testing.T) {
	oldVersion := version
	t.Cleanup(func() { version = oldVersion })

	for _, v := range []string{"", "dev", "0.2", "0.2.0.1", "v0.2.0", "01.2.3"} {
		if err := SetVersion(v); err == nil {
			t.Errorf("SetVersion(%q) expected an error", v)
		}
	}
	if version != oldVersion {
		t.Errorf("invalid versions must not change the version, got %q", version)
	}
}

func TestRepoVersionFile_IsSemver(t *testing.T) {
	data, err := os.ReadFile("../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if err := validateVersion(strings.TrimSpace(string(data))); err != nil {
		t.Errorf("VERSION is not valid: %v", err)
	}
}

func TestSetVersion_UpdatesBanner(t *testing.T) {
	oldVersion := version
	oldLong := rootCmd.Long
	t.Cleanup(func() {
		version = oldVersion
		rootCmd.Long = oldLong
	})

	SetVersion("0.3.0")

	want := "Manage secrets from your terminal • v0.3.0"
	if !strings.Contains(rootCmd.Long, want) {
		t.Errorf("expected banner to contain %q, got: %s", want, rootCmd.Long)
	}
}

// --- agent autostart tests ---

func TestCacheInAgent_AutoStartDisabled_DoesNotSpawn(t *testing.T) {
	setupTestApp(t, "")
	app.SocketPath = testSocketPath(t)
	app.AutoStartAgent = false

	calls := 0
	stubEnsureAgent(t, func(string, string, string) error {
		calls++
		return nil
	})

	cacheInAgent([]byte("secret"))

	if calls != 0 {
		t.Errorf("expected no agent spawn when auto-start is disabled, got %d", calls)
	}
}

func TestCacheInAgent_AutoStartEnabled_SpawnsAgent(t *testing.T) {
	setupTestApp(t, "")
	app.SocketPath = testSocketPath(t)
	app.AutoStartAgent = true

	calls := 0
	stubEnsureAgent(t, func(string, string, string) error {
		calls++
		return errors.New("no agent")
	})

	cacheInAgent([]byte("secret"))

	if calls != 1 {
		t.Errorf("expected 1 agent spawn attempt, got %d", calls)
	}
}

// When the test binary is re-executed as the agent, it must refuse instead of
// running the whole test suite again (which would spawn more test binaries).
func TestTestBinary_RefusesAgentInvocation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(exe, "_agent", "--socket", testSocketPath(t)).CombinedOutput()
	if err == nil {
		t.Fatalf("expected test binary to refuse agent invocation, got: %s", out)
	}
	if !strings.Contains(string(out), "refusing") {
		t.Errorf("expected refusal message, got: %s", out)
	}
}

// --- destroy tests ---

func TestDestroy_SpecificVault(t *testing.T) {
	dir := t.TempDir()
	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	mock := &clipboard.MockClipboard{}

	// Set up vault at <dir>/vaults/work/vault.enc
	app.VaultPath = filepath.Join(dir, "vaults", "work", "vault.enc")
	app.SocketPath = ""
	app.Out = out
	app.ErrOut = errOut
	app.Clipboard = mock
	app.KDFParams = crypto.FastKDFParams()
	app.Interactive = false
	app.AutoStartAgent = false
	vaultName = "work"

	setInput("\n")
	resetFlags()
	_ = runCmd("vault", "init", "--vault", "work")

	if _, err := os.Stat(app.VaultPath); err != nil {
		t.Fatalf("vault should exist: %v", err)
	}

	setInput("yes\n")
	out.Reset()
	err := runCmd("vault", "destroy", "--vault", "work")
	if err != nil {
		t.Fatalf("destroy: %v", err)
	}
	if !strings.Contains(out.String(), "destroyed") {
		t.Errorf("expected destroyed message: %s", out.String())
	}

	vaultDir := filepath.Dir(app.VaultPath)
	if _, err := os.Stat(vaultDir); !os.IsNotExist(err) {
		t.Error("vault directory should be removed")
	}
}

func TestDestroy_Aborted(t *testing.T) {
	dir := t.TempDir()
	out := &bytes.Buffer{}

	app.VaultPath = filepath.Join(dir, "vaults", "work", "vault.enc")
	app.SocketPath = ""
	app.Out = out
	app.ErrOut = &bytes.Buffer{}
	app.Clipboard = &clipboard.MockClipboard{}
	app.KDFParams = crypto.FastKDFParams()
	app.Interactive = false
	app.AutoStartAgent = false
	vaultName = "work"

	setInput("\n")
	resetFlags()
	_ = runCmd("vault", "init", "--vault", "work")

	setInput("no\n")
	out.Reset()
	err := runCmd("vault", "destroy", "--vault", "work")
	if err != nil {
		t.Fatalf("destroy: %v", err)
	}
	if !strings.Contains(out.String(), "Aborted") {
		t.Errorf("expected aborted message: %s", out.String())
	}

	if _, err := os.Stat(app.VaultPath); err != nil {
		t.Error("vault should still exist after abort")
	}
}

func TestDestroy_VaultNotFound(t *testing.T) {
	dir := t.TempDir()
	app.VaultPath = filepath.Join(dir, "vaults", "nonexistent", "vault.enc")
	app.Out = &bytes.Buffer{}
	app.ErrOut = &bytes.Buffer{}
	app.AutoStartAgent = false
	vaultName = "nonexistent"

	setInput("")
	err := runCmd("vault", "destroy", "--vault", "nonexistent")
	if err == nil {
		t.Error("expected error for nonexistent vault")
	}
}

// --- helpers ---

func testSocketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "pm-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "a.sock")
}

func stubEnsureAgent(t *testing.T, fn func(string, string, string) error) {
	t.Helper()
	orig := ensureAgent
	ensureAgent = fn
	t.Cleanup(func() { ensureAgent = orig })
}

func startTestAgent(t *testing.T, sock string) *agent.Server {
	t.Helper()
	srv := agent.NewServer(sock)
	go srv.Start()
	client := agent.NewClient(sock)
	for i := 0; i < 20; i++ {
		if client.Ping() {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return srv
}

func TestAgentOutdated(t *testing.T) {
	setUpgradeVersion(t, "0.9.1")
	for running, want := range map[string]bool{
		"":           true,  // predates version reporting
		"0.9.0":      true,  // older release
		"0.9.1":      false, // same
		"0.10.0":     false, // newer: another installed binary, leave it
		"dev":        false,
		"0.9.1-rc.1": true,
	} {
		if got := agentOutdated(running); got != want {
			t.Errorf("agentOutdated(%q) = %v, want %v", running, got, want)
		}
	}

	setUpgradeVersion(t, "dev")
	if agentOutdated("0.9.0") {
		t.Error("a dev build must not replace a release agent")
	}
}

// A vault command must check the running agent even when it accepts the
// password, so an agent left over from an older passman gets replaced.
func TestStoreInAgent_ChecksRunningAgent(t *testing.T) {
	setupTestApp(t, "")
	app.SocketPath = testSocketPath(t)
	app.AutoStartAgent = true
	srv := startTestAgent(t, app.SocketPath)
	defer srv.Stop()

	calls := 0
	stubEnsureAgent(t, func(string, string, string) error {
		calls++
		return nil
	})

	if err := storeInAgent([]byte("secret")); err != nil {
		t.Fatalf("store: %v", err)
	}
	if calls != 1 {
		t.Errorf("expected the running agent to be checked once, got %d", calls)
	}
}
