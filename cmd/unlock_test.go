package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/rogerio/passman/internal/agent"
	"github.com/rogerio/passman/internal/vault"
)

func initUnlockTestVault(t *testing.T) (stdout, stderr *bytes.Buffer, sock string) {
	t.Helper()
	out, errOut, _ := setupTestApp(t, "masterpass\nmasterpass\n")
	sock = testSocketPath(t)
	app.SocketPath = sock
	if err := runCmd("vault", "init"); err != nil {
		t.Fatalf("init: %v", err)
	}
	out.Reset()
	errOut.Reset()
	return out, errOut, sock
}

func TestUnlock_CachesPassword(t *testing.T) {
	out, errOut, sock := initUnlockTestVault(t)
	srv := startTestAgent(t, sock)
	defer srv.Stop()
	_ = agent.NewClient(sock).Lock()

	setInput("masterpass\n")
	if err := runCmd("unlock"); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if out.String() != "" {
		t.Errorf("unlock must not write to stdout, got %q", out.String())
	}
	if !strings.Contains(errOut.String(), `Vault "default" unlocked for 15 minutes`) {
		t.Errorf("unexpected status: %q", errOut.String())
	}

	pw, err := agent.NewClient(sock).Retrieve(app.VaultPath)
	if err != nil || string(pw) != "masterpass" {
		t.Fatalf("expected cached password, got %q, %v", pw, err)
	}

	// A follow-up command must not prompt.
	setInput("")
	if _, _, _, err := app.loadVault(); err != nil {
		t.Fatalf("loadVault after unlock: %v", err)
	}
}

func TestUnlock_WrongPassword_FailsAndDoesNotCache(t *testing.T) {
	_, _, sock := initUnlockTestVault(t)
	srv := startTestAgent(t, sock)
	defer srv.Stop()
	_ = agent.NewClient(sock).Lock()

	setInput("wrongpass\n")
	if err := runCmd("unlock"); err == nil {
		t.Fatal("expected error for wrong password")
	}
	if _, err := agent.NewClient(sock).Retrieve(app.VaultPath); err == nil {
		t.Error("wrong password must not be cached")
	}
}

func TestUnlock_AgentUnavailable_Fails(t *testing.T) {
	_, _, _ = initUnlockTestVault(t)

	setInput("masterpass\n")
	err := runCmd("unlock")
	if err == nil || !strings.Contains(err.Error(), "could not be cached") {
		t.Fatalf("expected cache failure, got %v", err)
	}
}

func TestUnlock_StartsAgentWhenAllowed(t *testing.T) {
	_, _, sock := initUnlockTestVault(t)
	app.AutoStartAgent = true

	var srv *agent.Server
	stubEnsureAgent(t, func(string, string, string) error {
		srv = startTestAgent(t, sock)
		return nil
	})
	t.Cleanup(func() {
		if srv != nil {
			srv.Stop()
		}
	})

	setInput("masterpass\n")
	if err := runCmd("unlock"); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if srv == nil {
		t.Fatal("expected the agent to be started")
	}
	if _, err := agent.NewClient(sock).Retrieve(app.VaultPath); err != nil {
		t.Errorf("expected cached password: %v", err)
	}
}

func TestUnlock_SessionTimeoutZero_FailsWithoutPrompt(t *testing.T) {
	_, errOut, sock := initUnlockTestVault(t)
	srv := startTestAgent(t, sock)
	defer srv.Stop()

	setInput("masterpass\n")
	if err := runCmd("vault", "config", "session-timeout", "0"); err != nil {
		t.Fatalf("config: %v", err)
	}
	errOut.Reset()

	setInput("")
	err := runCmd("unlock")
	if !errors.Is(err, errSessionCacheOff) {
		t.Fatalf("expected errSessionCacheOff, got %v", err)
	}
	if strings.Contains(errOut.String(), "Master password") {
		t.Error("must not prompt when the password cannot be cached")
	}
}

func TestUnlock_NoPasswordVault_Succeeds(t *testing.T) {
	_, errOut, _ := setupTestApp(t, "\n")
	app.SocketPath = testSocketPath(t)
	if err := runCmd("vault", "init"); err != nil {
		t.Fatalf("init: %v", err)
	}
	errOut.Reset()

	setInput("")
	if err := runCmd("unlock"); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if !strings.Contains(errOut.String(), "nothing to unlock") {
		t.Errorf("unexpected status: %q", errOut.String())
	}
}

func TestUnlock_MissingVault(t *testing.T) {
	setupTestApp(t, "")
	err := runCmd("unlock")
	if !errors.Is(err, vault.ErrVaultNotFound) {
		t.Fatalf("expected ErrVaultNotFound, got %v", err)
	}
}

func TestUnlock_NamedVault(t *testing.T) {
	_, errOut, sock := initUnlockTestVault(t)
	srv := startTestAgent(t, sock)
	defer srv.Stop()

	setInput("masterpass\n")
	if err := runCmd("--vault", "work", "unlock"); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if !strings.Contains(errOut.String(), `Vault "work" unlocked`) {
		t.Errorf("unexpected status: %q", errOut.String())
	}
}

func TestUnlock_RejectsArgs(t *testing.T) {
	initUnlockTestVault(t)
	if err := runCmd("unlock", "extra"); err == nil {
		t.Fatal("expected error for extra argument")
	}
}
