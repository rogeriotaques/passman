package agent

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rogerio/passman/internal/crypto"
	"github.com/rogerio/passman/internal/sshagent"
	psync "github.com/rogerio/passman/internal/sync"
	"github.com/rogerio/passman/internal/vault"
	"golang.org/x/crypto/ssh"
	sshagentproto "golang.org/x/crypto/ssh/agent"
)

func testKeyPEM(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}

// writeTestVault creates an encrypted vault holding the given entries and
// returns its path.
func writeTestVault(t *testing.T, password string, entries ...vault.Entry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vault.enc")
	store := &vault.Store{Path: path, KDFParams: crypto.FastKDFParams()}
	v := &vault.Vault{Entries: entries}
	if err := store.Save(v, []byte(password)); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeVaultIn creates <vaultsDir>/<name>/vault.enc, the layout the agent
// scans for locked vaults.
func writeVaultIn(t *testing.T, vaultsDir, name, password string, entries ...vault.Entry) string {
	t.Helper()
	path := filepath.Join(vaultsDir, name, "vault.enc")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	store := &vault.Store{Path: path, KDFParams: crypto.FastKDFParams()}
	if err := store.Save(&vault.Vault{Entries: entries}, []byte(password)); err != nil {
		t.Fatal(err)
	}
	return path
}

func startSSHServer(t *testing.T, cfg SSHConfig) (*Server, *Client, string) {
	t.Helper()
	sock := shortSocketPath(t)
	cfg.SocketPath = filepath.Join(filepath.Dir(sock), "ssh.sock")
	srv := NewServer(sock)
	srv.EnableSSH(cfg)
	go srv.Start()

	client := NewClient(sock)
	for i := 0; i < 20; i++ {
		if client.Ping() {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Cleanup(func() { srv.Stop() })
	return srv, client, cfg.SocketPath
}

func sshKeys(t *testing.T, sshSock string) []*sshagentproto.Key {
	t.Helper()
	conn, err := net.Dial("unix", sshSock)
	if err != nil {
		t.Fatalf("dial ssh socket: %v", err)
	}
	defer conn.Close()
	keys, err := sshagentproto.NewClient(conn).List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return keys
}

func TestServer_StoreLoadsSSHKeys(t *testing.T) {
	vaultPath := writeTestVault(t, "pw",
		vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)},
		vault.Entry{Name: "token", Value: "not a key"},
	)
	_, client, sshSock := startSSHServer(t, SSHConfig{Confirm: func(sshagent.SignRequest) bool { return true }})

	if err := client.Store(vaultPath, []byte("pw"), time.Minute); err != nil {
		t.Fatalf("store: %v", err)
	}
	keys := sshKeys(t, sshSock)
	if len(keys) != 1 || keys[0].Comment != "ssh/id" {
		t.Fatalf("expected the vault's key to be served, got %+v", keys)
	}

	if err := client.Lock(); err != nil {
		t.Fatalf("lock: %v", err)
	}
	if keys := sshKeys(t, sshSock); len(keys) != 0 {
		t.Errorf("expected no keys after lock, got %d", len(keys))
	}
	if !client.Ping() {
		t.Error("control socket should still answer after lock")
	}
}

func TestServer_StoreReloadsWhenVaultChanges(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/one", Value: testKeyPEM(t)})
	_, client, sshSock := startSSHServer(t, SSHConfig{})

	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	if keys := sshKeys(t, sshSock); len(keys) != 1 {
		t.Fatalf("expected 1 key, got %d", len(keys))
	}

	store := &vault.Store{Path: vaultPath, KDFParams: crypto.FastKDFParams()}
	v, err := store.Load([]byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	_ = v.Add(vault.Entry{Name: "ssh/two", Value: testKeyPEM(t)})
	time.Sleep(10 * time.Millisecond)
	if err := store.Save(v, []byte("pw")); err != nil {
		t.Fatal(err)
	}

	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	if keys := sshKeys(t, sshSock); len(keys) != 2 {
		t.Errorf("expected 2 keys after the vault changed, got %d", len(keys))
	}
}

func TestServer_StoreReloadsKeysAfterTheyExpired(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	srv, client, sshSock := startSSHServer(t, SSHConfig{})

	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	srv.keyring.Expire(time.Now().Add(24 * time.Hour))
	if keys := sshKeys(t, sshSock); len(keys) != 0 {
		t.Fatalf("expected the keys to have expired, got %d", len(keys))
	}

	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	if keys := sshKeys(t, sshSock); len(keys) != 1 {
		t.Errorf("an unlock after the keys expired must load them again, got %d", len(keys))
	}
}

func TestServer_SSHDisabledForVault(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	cfg := &psync.Config{}
	_ = cfg.Set("ssh-timeout", "0")
	if err := psync.SaveConfig(filepath.Dir(vaultPath), cfg); err != nil {
		t.Fatal(err)
	}
	_, client, sshSock := startSSHServer(t, SSHConfig{})

	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	if keys := sshKeys(t, sshSock); len(keys) != 0 {
		t.Errorf("ssh-timeout 0 must keep keys out of the agent, got %d", len(keys))
	}
}

func TestServer_StoreWithMissingVaultIsHarmless(t *testing.T) {
	_, client, sshSock := startSSHServer(t, SSHConfig{})

	if err := client.Store("/vault/missing.enc", []byte("pw"), time.Minute); err != nil {
		t.Fatalf("store: %v", err)
	}
	if keys := sshKeys(t, sshSock); len(keys) != 0 {
		t.Errorf("expected no keys, got %d", len(keys))
	}
}

func TestServer_SSHOnDemandUnlock(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	prompts := 0
	_, client, sshSock := startSSHServer(t, SSHConfig{
		UnlockVault: vaultPath,
		PromptPassword: func(string) ([]byte, error) {
			prompts++
			return []byte("pw"), nil
		},
	})

	keys := sshKeys(t, sshSock)
	if len(keys) != 1 || prompts != 1 {
		t.Fatalf("expected on-demand unlock to load 1 key with 1 prompt, got %d keys, %d prompts", len(keys), prompts)
	}
	if _, err := client.Retrieve(vaultPath); err == nil {
		t.Error("on-demand unlock must not cache the master password")
	}

	sshKeys(t, sshSock)
	if prompts != 1 {
		t.Error("no prompt expected while keys are loaded")
	}
}

func TestServer_SSHOnDemandUnlock_WrongPasswordAndCooldown(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	prompts := 0
	_, _, sshSock := startSSHServer(t, SSHConfig{
		UnlockVault: vaultPath,
		PromptPassword: func(string) ([]byte, error) {
			prompts++
			return []byte("wrong"), nil
		},
	})

	if keys := sshKeys(t, sshSock); len(keys) != 0 {
		t.Fatalf("wrong password must not load keys, got %d", len(keys))
	}
	sshKeys(t, sshSock)
	if prompts != 1 {
		t.Errorf("expected a single prompt within the cooldown, got %d", prompts)
	}
}

func TestServer_SSHOnDemandUnlock_NoPasswordVault(t *testing.T) {
	vaultPath := writeTestVault(t, "", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	cfg := &psync.Config{NoPassword: true}
	if err := psync.SaveConfig(filepath.Dir(vaultPath), cfg); err != nil {
		t.Fatal(err)
	}
	_, _, sshSock := startSSHServer(t, SSHConfig{
		UnlockVault: vaultPath,
		PromptPassword: func(string) ([]byte, error) {
			t.Fatal("must not prompt for a passwordless vault")
			return nil, nil
		},
	})

	if keys := sshKeys(t, sshSock); len(keys) != 1 {
		t.Errorf("expected 1 key, got %d", len(keys))
	}
}

func TestServer_Idle(t *testing.T) {
	srv := NewServer(shortSocketPath(t))
	if !srv.idle() {
		t.Error("a fresh server with no SSH support is idle")
	}

	srv.EnableSSH(SSHConfig{SocketPath: "x", UnlockVault: "/vault.enc"})
	if srv.idle() {
		t.Error("a server that can unlock on demand must stay alive for ssh clients")
	}

	srv = NewServer(shortSocketPath(t))
	srv.EnableSSH(SSHConfig{SocketPath: "x"})
	srv.keyring.Load("v", []vault.Entry{{Name: "k", Value: testKeyPEM(t)}}, sshagent.LoadOptions{TTL: time.Hour})
	if srv.idle() {
		t.Error("a server holding ssh keys is not idle")
	}
}

func TestServer_StopRemovesSSHSocket(t *testing.T) {
	srv, _, sshSock := startSSHServer(t, SSHConfig{})
	if _, err := os.Stat(sshSock); err != nil {
		t.Fatalf("ssh socket should exist while running: %v", err)
	}
	srv.Stop()
	if _, err := os.Stat(sshSock); !os.IsNotExist(err) {
		t.Error("ssh socket should be removed on stop")
	}
}

func TestServer_SSHOnDemandUnlock_BacksOffAfterCancel(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	prompts := 0
	srv, _, sshSock := startSSHServer(t, SSHConfig{
		UnlockVault: vaultPath,
		PromptPassword: func(string) ([]byte, error) {
			prompts++
			return nil, nil // cancelled
		},
	})

	sshKeys(t, sshSock) // 1st prompt, cancelled: cooldown doubles to 20s
	srv.mu.Lock()
	srv.ssh.backoff[vaultPath].lastPrompt = time.Now().Add(-25 * time.Second)
	srv.mu.Unlock()
	sshKeys(t, sshSock) // 2nd prompt, cancelled: cooldown doubles to 40s
	if prompts != 2 {
		t.Fatalf("expected a second prompt after the doubled cooldown, got %d", prompts)
	}

	srv.mu.Lock()
	srv.ssh.backoff[vaultPath].lastPrompt = time.Now().Add(-25 * time.Second)
	srv.mu.Unlock()
	sshKeys(t, sshSock)
	if prompts != 2 {
		t.Errorf("25s is inside the 40s cooldown after two cancellations, got %d prompts", prompts)
	}
}

func TestServer_SSHOnDemandUnlock_Disabled(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	cfg := &psync.Config{}
	_ = cfg.Set("ssh-unlock-prompt", "off")
	if err := psync.SaveConfig(filepath.Dir(vaultPath), cfg); err != nil {
		t.Fatal(err)
	}
	_, _, sshSock := startSSHServer(t, SSHConfig{
		UnlockVault: vaultPath,
		PromptPassword: func(string) ([]byte, error) {
			t.Fatal("must not prompt when ssh-unlock-prompt is off")
			return nil, nil
		},
	})

	if keys := sshKeys(t, sshSock); len(keys) != 0 {
		t.Errorf("expected no keys, got %d", len(keys))
	}
}

func TestServer_StartReturnsOnlyAfterCleanup(t *testing.T) {
	sock := shortSocketPath(t)
	sshSock := filepath.Join(filepath.Dir(sock), "ssh.sock")
	srv := NewServer(sock)
	srv.EnableSSH(SSHConfig{SocketPath: sshSock})
	returned := make(chan error, 1)
	go func() { returned <- srv.Start() }()
	client := NewClient(sock)
	for i := 0; i < 20 && !client.Ping(); i++ {
		time.Sleep(50 * time.Millisecond)
	}

	go srv.Stop()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after Stop")
	}
	// The agent process exits as soon as Start returns.
	for _, p := range []string{sock, sshSock} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still on disk when Start returned", filepath.Base(p))
		}
	}
}

func sshSign(t *testing.T, sshSock string, key ssh.PublicKey) error {
	t.Helper()
	conn, err := net.Dial("unix", sshSock)
	if err != nil {
		t.Fatalf("dial ssh socket: %v", err)
	}
	defer conn.Close()
	data := []byte("challenge")
	sig, err := sshagentproto.NewClient(conn).Sign(key, data)
	if err != nil {
		return err
	}
	if err := key.Verify(data, sig); err != nil {
		t.Fatalf("signature does not verify: %v", err)
	}
	return nil
}

func publicKeyOf(t *testing.T, pemKey string) ssh.PublicKey {
	t.Helper()
	signer, err := ssh.ParsePrivateKey([]byte(pemKey))
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

// lockedSSHServer starts an agent that unlocks vaultPath on demand, unlocks
// it once so the public key cache exists, then locks it again.
func lockedSSHServer(t *testing.T, vaultPath string, cfg SSHConfig) (*Server, string) {
	t.Helper()
	cfg.UnlockVault = vaultPath
	cfg.VaultsDir = filepath.Dir(filepath.Dir(vaultPath))
	srv, client, sshSock := startSSHServer(t, cfg)
	if err := client.Store(vaultPath, []byte("pw"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := client.Lock(); err != nil {
		t.Fatal(err)
	}
	return srv, sshSock
}

func TestServer_StoreWritesPublicKeyCache(t *testing.T) {
	key := testKeyPEM(t)
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: key}, vault.Entry{Name: "token", Value: "x"})
	_, client, _ := startSSHServer(t, SSHConfig{})

	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	keys := sshagent.ReadPublicKeys(sshagent.PublicKeysPath(vaultPath))
	if len(keys) != 1 || keys[0].Name != "ssh/id" || !bytes.Equal(keys[0].Key.Marshal(), publicKeyOf(t, key).Marshal()) {
		t.Fatalf("expected the vault's public key in the cache, got %+v", keys)
	}
}

func TestServer_ListsCachedKeysWhileLockedWithoutPrompting(t *testing.T) {
	key := testKeyPEM(t)
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: key})
	_, sshSock := lockedSSHServer(t, vaultPath, SSHConfig{
		PromptPassword: func(string) ([]byte, error) {
			t.Fatal("listing keys must not prompt when they are cached")
			return nil, nil
		},
	})

	keys := sshKeys(t, sshSock)
	if len(keys) != 1 || keys[0].Comment != "ssh/id" {
		t.Fatalf("expected the cached key while locked, got %+v", keys)
	}
}

func TestServer_SignWhileLockedUnlocksOnce(t *testing.T) {
	key := testKeyPEM(t)
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: key})
	prompts, confirms := 0, 0
	var message string
	_, sshSock := lockedSSHServer(t, vaultPath, SSHConfig{
		Confirm: func(sshagent.SignRequest) bool { confirms++; return true },
		PromptPassword: func(msg string) ([]byte, error) {
			prompts++
			message = msg
			return []byte("pw"), nil
		},
	})

	pub := publicKeyOf(t, key)
	if err := sshSign(t, sshSock, pub); err != nil {
		t.Fatalf("sign after unlock: %v", err)
	}
	if prompts != 1 || confirms != 0 {
		t.Errorf("expected one password prompt and no Allow dialog, got %d prompts, %d confirms", prompts, confirms)
	}
	if !strings.Contains(message, "ssh/id") || !strings.Contains(message, "locked") {
		t.Errorf("prompt should name the key and say the vault is locked: %q", message)
	}

	if err := sshSign(t, sshSock, pub); err != nil {
		t.Fatal(err)
	}
	if prompts != 1 {
		t.Errorf("keys stay loaded after the unlock, got %d prompts", prompts)
	}
}

func TestServer_SignWhileLockedCancelled(t *testing.T) {
	key := testKeyPEM(t)
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: key})
	prompts := 0
	srv, sshSock := lockedSSHServer(t, vaultPath, SSHConfig{
		Confirm: func(sshagent.SignRequest) bool { t.Fatal("no Allow dialog after a cancelled unlock"); return false },
		PromptPassword: func(string) ([]byte, error) {
			prompts++
			return nil, nil
		},
	})

	pub := publicKeyOf(t, key)
	if err := sshSign(t, sshSock, pub); err == nil {
		t.Fatal("a cancelled unlock must refuse the signature")
	}
	if err := sshSign(t, sshSock, pub); err == nil {
		t.Fatal("a refusal inside the cooldown must not sign")
	}
	if prompts != 1 {
		t.Errorf("expected one prompt inside the cooldown, got %d", prompts)
	}
	if srv.keyring.Loaded(vaultPath) {
		t.Error("keys must stay unloaded")
	}
	if keys := sshKeys(t, sshSock); len(keys) != 1 {
		t.Errorf("the cached key must still be listed, got %d", len(keys))
	}
}

func TestServer_ConcurrentSignsWhileLockedShareOnePrompt(t *testing.T) {
	key := testKeyPEM(t)
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: key})
	var mu sync.Mutex
	prompts := 0
	_, sshSock := lockedSSHServer(t, vaultPath, SSHConfig{
		Confirm: func(sshagent.SignRequest) bool { return true },
		PromptPassword: func(string) ([]byte, error) {
			mu.Lock()
			prompts++
			mu.Unlock()
			time.Sleep(100 * time.Millisecond)
			return []byte("pw"), nil
		},
	})

	pub := publicKeyOf(t, key)
	errs := make(chan error, 3)
	for i := 0; i < 3; i++ {
		go func() { errs <- sshSign(t, sshSock, pub) }()
	}
	for i := 0; i < 3; i++ {
		if err := <-errs; err != nil {
			t.Errorf("sign: %v", err)
		}
	}
	if prompts != 1 {
		t.Errorf("expected one shared prompt, got %d", prompts)
	}
}

func TestServer_SSHTimeoutZeroRemovesPublicKeyCache(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	_, client, sshSock := startSSHServer(t, SSHConfig{UnlockVault: vaultPath})
	_ = client.Store(vaultPath, []byte("pw"), time.Minute)

	cfg := &psync.Config{}
	_ = cfg.Set("ssh-timeout", "0")
	if err := psync.SaveConfig(filepath.Dir(vaultPath), cfg); err != nil {
		t.Fatal(err)
	}
	_ = client.Store(vaultPath, []byte("pw"), time.Minute)

	if _, err := os.Stat(sshagent.PublicKeysPath(vaultPath)); !os.IsNotExist(err) {
		t.Error("ssh-timeout 0 must remove the public key cache")
	}
	if keys := sshKeys(t, sshSock); len(keys) != 0 {
		t.Errorf("expected no keys, got %d", len(keys))
	}
}

func TestServer_StoreRenewsSSHKeyTTL(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	cfg := &psync.Config{}
	_ = cfg.Set("ssh-timeout", "10")
	if err := psync.SaveConfig(filepath.Dir(vaultPath), cfg); err != nil {
		t.Fatal(err)
	}
	srv, client, _ := startSSHServer(t, SSHConfig{})

	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	srv.keyring.Extend(vaultPath, time.Minute) // as if 9 of the 10 minutes had passed
	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	srv.keyring.Expire(time.Now().Add(5 * time.Minute))
	if !srv.keyring.Loaded(vaultPath) {
		t.Error("an unlock must restart the keys' ssh-timeout")
	}
}

// twoLockedVaults starts an agent over a vaults dir holding "default" and
// "work" (passwords "pw" and "workpw"), each with one key, both locked again
// after a first unlock wrote their public key lists.
func twoLockedVaults(t *testing.T, cfg SSHConfig) (srv *Server, sshSock, defaultVault, workVault string, defaultKey, workKey ssh.PublicKey) {
	t.Helper()
	dir := t.TempDir()
	dk, wk := testKeyPEM(t), testKeyPEM(t)
	defaultVault = writeVaultIn(t, dir, "default", "pw", vault.Entry{Name: "ssh/id_ed25519", Value: dk})
	workVault = writeVaultIn(t, dir, "work", "workpw", vault.Entry{Name: "ssh/aws-prod", Value: wk})
	cfg.VaultsDir = dir
	cfg.UnlockVault = defaultVault
	srv, client, sshSock := startSSHServer(t, cfg)
	_ = client.Store(defaultVault, []byte("pw"), time.Minute)
	_ = client.Store(workVault, []byte("workpw"), time.Minute)
	if err := client.Lock(); err != nil {
		t.Fatal(err)
	}
	return srv, sshSock, defaultVault, workVault, publicKeyOf(t, dk), publicKeyOf(t, wk)
}

func TestServer_ListsLockedKeysOfEveryVault(t *testing.T) {
	_, sshSock, _, _, _, _ := twoLockedVaults(t, SSHConfig{
		PromptPassword: func(string) ([]byte, error) {
			t.Fatal("listing must not prompt")
			return nil, nil
		},
	})

	keys := sshKeys(t, sshSock)
	if len(keys) != 2 || keys[0].Comment != "ssh/id_ed25519" || keys[1].Comment != "ssh/aws-prod" {
		t.Fatalf("expected the keys of both locked vaults, got %+v", keys)
	}
}

func TestServer_SignUnlocksOnlyTheVaultHoldingTheKey(t *testing.T) {
	var messages []string
	srv, sshSock, defaultVault, workVault, _, workKey := twoLockedVaults(t, SSHConfig{
		Confirm: func(sshagent.SignRequest) bool { return true },
		PromptPassword: func(msg string) ([]byte, error) {
			messages = append(messages, msg)
			return []byte("workpw"), nil
		},
	})

	if err := sshSign(t, sshSock, workKey); err != nil {
		t.Fatalf("sign with the work key: %v", err)
	}
	if len(messages) != 1 || !strings.Contains(messages[0], `"work"`) || !strings.Contains(messages[0], "ssh/aws-prod") {
		t.Fatalf("expected one prompt naming the work vault and key, got %q", messages)
	}
	if !srv.keyring.Loaded(workVault) || srv.keyring.Loaded(defaultVault) {
		t.Error("only the vault holding the key must be unlocked")
	}
	if keys := sshKeys(t, sshSock); len(keys) != 2 {
		t.Errorf("the default vault's key must still be listed, got %d keys", len(keys))
	}
}

func TestServer_UnlockCooldownIsPerVault(t *testing.T) {
	prompts := 0
	_, sshSock, _, _, defaultKey, workKey := twoLockedVaults(t, SSHConfig{
		Confirm: func(sshagent.SignRequest) bool { return true },
		PromptPassword: func(msg string) ([]byte, error) {
			prompts++
			if strings.Contains(msg, `"work"`) {
				return nil, nil // cancelled
			}
			return []byte("pw"), nil
		},
	})

	if err := sshSign(t, sshSock, workKey); err == nil {
		t.Fatal("a cancelled unlock must refuse")
	}
	if err := sshSign(t, sshSock, defaultKey); err != nil {
		t.Fatalf("another vault must not inherit the cooldown: %v", err)
	}
	if prompts != 2 {
		t.Errorf("expected one prompt per vault, got %d", prompts)
	}
}

func TestServer_UnlockPromptOffForOneVault(t *testing.T) {
	prompts := 0
	_, sshSock, _, workVault, defaultKey, workKey := twoLockedVaults(t, SSHConfig{
		Confirm: func(sshagent.SignRequest) bool { return true },
		PromptPassword: func(string) ([]byte, error) {
			prompts++
			return []byte("pw"), nil
		},
	})
	cfg := &psync.Config{}
	_ = cfg.Set("ssh-unlock-prompt", "off")
	if err := psync.SaveConfig(filepath.Dir(workVault), cfg); err != nil {
		t.Fatal(err)
	}

	if err := sshSign(t, sshSock, workKey); err == nil {
		t.Error("ssh-unlock-prompt off must refuse without a dialog")
	}
	if prompts != 0 {
		t.Fatalf("expected no prompt for the work vault, got %d", prompts)
	}
	if err := sshSign(t, sshSock, defaultKey); err != nil || prompts != 1 {
		t.Errorf("the default vault still unlocks on demand: err %v, %d prompts", err, prompts)
	}
}

func TestServer_SSHTimeoutZeroVaultIsNotListed(t *testing.T) {
	_, sshSock, _, workVault, _, _ := twoLockedVaults(t, SSHConfig{})
	cfg := &psync.Config{}
	_ = cfg.Set("ssh-timeout", "0")
	if err := psync.SaveConfig(filepath.Dir(workVault), cfg); err != nil {
		t.Fatal(err)
	}

	if keys := sshKeys(t, sshSock); len(keys) != 1 || keys[0].Comment != "ssh/id_ed25519" {
		t.Errorf("a vault with ssh-timeout 0 must not be listed, got %+v", keys)
	}
}

func TestServer_NoUnlockDialogForMissingVault(t *testing.T) {
	_, _, sshSock := startSSHServer(t, SSHConfig{
		UnlockVault: filepath.Join(t.TempDir(), "default", "vault.enc"),
		PromptPassword: func(string) ([]byte, error) {
			t.Fatal("no dialog for a vault that does not exist")
			return nil, nil
		},
	})

	if keys := sshKeys(t, sshSock); len(keys) != 0 {
		t.Errorf("expected no keys, got %d", len(keys))
	}
}

// The user's report: once ssh-timeout passed, the unlock dialog took the
// password but loaded nothing, because the vault was remembered as loaded.
// ssh then fell back to its IdentityFile and failed.
func TestServer_SSHOnDemandUnlockAfterKeysExpired(t *testing.T) {
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: testKeyPEM(t)})
	prompts := 0
	srv, client, sshSock := startSSHServer(t, SSHConfig{
		UnlockVault: vaultPath,
		PromptPassword: func(string) ([]byte, error) {
			prompts++
			return []byte("pw"), nil
		},
	})
	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	os.Remove(sshagent.PublicKeysPath(vaultPath))
	srv.keyring.Expire(time.Now().Add(24 * time.Hour))

	if keys := sshKeys(t, sshSock); len(keys) != 1 || prompts != 1 {
		t.Errorf("the unlock dialog must load the expired keys again, got %d keys, %d prompts", len(keys), prompts)
	}
}

func TestServer_SignWhileLockedAfterKeysExpired(t *testing.T) {
	key := testKeyPEM(t)
	vaultPath := writeTestVault(t, "pw", vault.Entry{Name: "ssh/id", Value: key})
	prompts := 0
	srv, client, sshSock := startSSHServer(t, SSHConfig{
		UnlockVault: vaultPath,
		VaultsDir:   filepath.Dir(filepath.Dir(vaultPath)),
		PromptPassword: func(string) ([]byte, error) {
			prompts++
			return []byte("pw"), nil
		},
	})
	_ = client.Store(vaultPath, []byte("pw"), time.Minute)
	srv.keyring.Expire(time.Now().Add(24 * time.Hour))

	if err := sshSign(t, sshSock, publicKeyOf(t, key)); err != nil {
		t.Fatalf("sign after unlocking expired keys: %v", err)
	}
	if prompts != 1 {
		t.Errorf("expected one unlock dialog, got %d", prompts)
	}
}
