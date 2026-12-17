package sshagent

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rogerio/passman/internal/vault"
)

func TestPublicKeys_RoundTrip(t *testing.T) {
	edKey, edPub := ed25519PEM(t)
	rsaKey, rsaPub := rsaPEM(t)
	path := filepath.Join(t.TempDir(), PublicKeysFile)

	err := WritePublicKeys(path, []vault.Entry{
		{Name: "ssh/id_ed25519", Value: edKey},
		{Name: "api-token", Value: "not a key"},
		{Name: "ssh/aws prod", Value: rsaKey},
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	data, _ := os.ReadFile(path)
	if bytes.Contains(data, []byte("PRIVATE")) || bytes.Contains(data, []byte("not a key")) {
		t.Fatalf("cache must hold public keys only:\n%s", data)
	}

	keys := ReadPublicKeys(path)
	if len(keys) != 2 {
		t.Fatalf("read %d keys, want 2", len(keys))
	}
	if keys[0].Name != "ssh/id_ed25519" || !bytes.Equal(keys[0].Key.Marshal(), edPub.Marshal()) {
		t.Errorf("first key %q does not match", keys[0].Name)
	}
	if keys[1].Name != "ssh/aws prod" || !bytes.Equal(keys[1].Key.Marshal(), rsaPub.Marshal()) {
		t.Errorf("second key %q does not match", keys[1].Name)
	}
}

func TestPublicKeys_NoKeysRemovesFile(t *testing.T) {
	edKey, _ := ed25519PEM(t)
	path := filepath.Join(t.TempDir(), PublicKeysFile)
	_ = WritePublicKeys(path, []vault.Entry{{Name: "ssh/id", Value: edKey}})

	if err := WritePublicKeys(path, []vault.Entry{{Name: "token", Value: "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("cache must be removed when the vault holds no keys")
	}
	if err := WritePublicKeys(path, nil); err != nil {
		t.Errorf("removing a missing cache must not fail: %v", err)
	}
}

func TestPublicKeys_UnchangedIsNotRewritten(t *testing.T) {
	edKey, _ := ed25519PEM(t)
	path := filepath.Join(t.TempDir(), PublicKeysFile)
	entries := []vault.Entry{{Name: "ssh/id", Value: edKey}}
	_ = WritePublicKeys(path, entries)
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(path, old, old)

	_ = WritePublicKeys(path, entries)
	info, _ := os.Stat(path)
	if !info.ModTime().Equal(old) {
		t.Error("an unchanged cache must not be rewritten")
	}
}

func TestPublicKeys_MissingOrGarbage(t *testing.T) {
	dir := t.TempDir()
	if keys := ReadPublicKeys(filepath.Join(dir, "missing")); keys != nil {
		t.Errorf("missing file: got %d keys", len(keys))
	}
	garbage := filepath.Join(dir, "garbage")
	_ = os.WriteFile(garbage, []byte("not a key\n"), 0600)
	if keys := ReadPublicKeys(garbage); len(keys) != 0 {
		t.Errorf("garbage: got %d keys", len(keys))
	}
}
