package sshagent

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rogerio/passman/internal/vault"
	"golang.org/x/crypto/ssh"
)

func TestPublicKeyFileName(t *testing.T) {
	cases := map[string]string{
		"ssh/id_ed25519":    "id_ed25519.pub",
		"ssh/wovn-west.pem": "wovn-west.pub",
		"ssh/aws/prod":      "aws-prod.pub",
		"github":            "github.pub",
		"ssh/aws prod":      "aws-prod.pub",
		"ssh/../evil":       "evil.pub",
		"ssh/":              "",
		"ssh/..":            "",
	}
	for entry, want := range cases {
		if got := PublicKeyFileName(entry); got != want {
			t.Errorf("PublicKeyFileName(%q) = %q, want %q", entry, got, want)
		}
	}
}

func TestWritePublicKeys_OneFilePerKey(t *testing.T) {
	edKey, edPub := ed25519PEM(t)
	rsaKey, rsaPub := rsaPEM(t)
	dir := filepath.Join(t.TempDir(), "ssh")

	err := WritePublicKeys(dir, []vault.Entry{
		{Name: "ssh/id_ed25519", Value: edKey},
		{Name: "api-token", Value: "not a key"},
		{Name: "ssh/aws.pem", Value: rsaKey},
	})
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("dir must exist with 0700: %v %v", info, err)
	}

	for file, want := range map[string]ssh.PublicKey{"id_ed25519.pub": edPub, "aws.pub": rsaPub} {
		path := filepath.Join(dir, file)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if info.Mode().Perm() != 0600 {
			t.Errorf("%s mode %v, want 0600", file, info.Mode().Perm())
		}
		data, _ := os.ReadFile(path)
		pub, _, _, _, err := ssh.ParseAuthorizedKey(data)
		if err != nil || !bytes.Equal(pub.Marshal(), want.Marshal()) {
			t.Errorf("%s does not hold the right public key: %s", file, data)
		}
		if bytes.Contains(data, []byte("PRIVATE")) {
			t.Errorf("%s must hold the public key only", file)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("expected exactly 2 files, got %d", len(entries))
	}

	keys := ReadPublicKeys(dir)
	if len(keys) != 2 || keys[0].Name != "ssh/aws.pem" || keys[1].Name != "ssh/id_ed25519" {
		t.Fatalf("unexpected keys read back: %+v", keys)
	}
}

func TestWritePublicKeys_RemovesOnlyItsOwnStaleFiles(t *testing.T) {
	k1, _ := ed25519PEM(t)
	k2, _ := ed25519PEM(t)
	_, userPub := ed25519PEM(t)
	dir := filepath.Join(t.TempDir(), "ssh")
	_ = WritePublicKeys(dir, []vault.Entry{{Name: "ssh/one", Value: k1}, {Name: "ssh/two", Value: k2}})
	userFile := filepath.Join(dir, "mine.pub")
	_ = os.WriteFile(userFile, ssh.MarshalAuthorizedKey(userPub), 0644)
	notes := filepath.Join(dir, "notes.txt")
	_ = os.WriteFile(notes, []byte("hi"), 0600)

	if err := WritePublicKeys(dir, []vault.Entry{{Name: "ssh/one", Value: k1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "two.pub")); !os.IsNotExist(err) {
		t.Error("the file of a removed key must be deleted")
	}
	for _, p := range []string{filepath.Join(dir, "one.pub"), userFile, notes} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s must be kept: %v", filepath.Base(p), err)
		}
	}
	if keys := ReadPublicKeys(dir); len(keys) != 1 || keys[0].Name != "ssh/one" {
		t.Errorf("only passman's files are read back, got %+v", keys)
	}

	if err := WritePublicKeys(dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "one.pub")); !os.IsNotExist(err) {
		t.Error("no keys left: passman's files must be gone")
	}
	if _, err := os.Stat(userFile); err != nil {
		t.Error("the user's own file must survive")
	}
}

func TestWritePublicKeys_NeverOverwritesTheUsersFile(t *testing.T) {
	k, _ := ed25519PEM(t)
	_, userPub := ed25519PEM(t)
	dir := t.TempDir()
	userLine := ssh.MarshalAuthorizedKey(userPub)
	_ = os.WriteFile(filepath.Join(dir, "id.pub"), userLine, 0644)

	_ = WritePublicKeys(dir, []vault.Entry{{Name: "ssh/id", Value: k}})
	if data, _ := os.ReadFile(filepath.Join(dir, "id.pub")); !bytes.Equal(data, userLine) {
		t.Error("a file passman did not write must not be replaced")
	}
}

func TestWritePublicKeys_UnchangedIsNotRewritten(t *testing.T) {
	k, _ := ed25519PEM(t)
	dir := t.TempDir()
	entries := []vault.Entry{{Name: "ssh/id", Value: k}}
	_ = WritePublicKeys(dir, entries)
	path := filepath.Join(dir, "id.pub")
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(path, old, old)

	_ = WritePublicKeys(dir, entries)
	if info, _ := os.Stat(path); !info.ModTime().Equal(old) {
		t.Error("an unchanged file must not be rewritten")
	}
}

func TestWritePublicKeys_CollidingNamesFirstWins(t *testing.T) {
	k1, _ := ed25519PEM(t)
	k2, _ := ed25519PEM(t)
	dir := t.TempDir()
	entries := []vault.Entry{{Name: "ssh/aws.pem", Value: k1}, {Name: "ssh/aws", Value: k2}}

	_ = WritePublicKeys(dir, entries)
	keys := ReadPublicKeys(dir)
	if len(keys) != 1 || keys[0].Name != "ssh/aws" {
		t.Fatalf("expected the first entry by name to own aws.pub, got %+v", keys)
	}
	files := PublicKeyFiles(entries)
	if files["ssh/aws"] != "aws.pub" || files["ssh/aws.pem"] != "" {
		t.Errorf("unexpected mapping: %v", files)
	}
}

func TestWritePublicKeys_NoKeysCreatesNoDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ssh")
	if err := WritePublicKeys(dir, []vault.Entry{{Name: "token", Value: "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("a vault without keys must not create the directory")
	}
}

func TestReadPublicKeys_MissingDir(t *testing.T) {
	if keys := ReadPublicKeys(filepath.Join(t.TempDir(), "missing")); keys != nil {
		t.Errorf("got %d keys", len(keys))
	}
}

func TestPublicKeyComment_KeepsEntryNameWithSpaces(t *testing.T) {
	k, _ := ed25519PEM(t)
	dir := t.TempDir()
	_ = WritePublicKeys(dir, []vault.Entry{{Name: "ssh/aws prod", Value: k}})
	data, _ := os.ReadFile(filepath.Join(dir, "aws-prod.pub"))
	if !strings.HasSuffix(strings.TrimSpace(string(data)), "passman:ssh/aws prod") {
		t.Errorf("comment should name the entry: %s", data)
	}
	if keys := ReadPublicKeys(dir); len(keys) != 1 || keys[0].Name != "ssh/aws prod" {
		t.Errorf("unexpected keys: %+v", keys)
	}
}
