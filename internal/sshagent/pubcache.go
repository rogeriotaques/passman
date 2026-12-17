package sshagent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/rogerio/passman/internal/vault"
	"golang.org/x/crypto/ssh"
)

// PublicKeysFile sits next to a vault and holds, in authorized_keys format,
// the public keys of the SSH private keys stored in it. The agent lists them
// while the vault is locked.
const PublicKeysFile = "ssh-keys.pub"

// PublicKeysPath returns the public key cache of the vault at vaultPath.
func PublicKeysPath(vaultPath string) string {
	return filepath.Join(filepath.Dir(vaultPath), PublicKeysFile)
}

// WritePublicKeys records the public keys of the private keys in entries. It
// removes the file when there are none and leaves it untouched when nothing
// changed.
func WritePublicKeys(path string, entries []vault.Entry) error {
	var buf bytes.Buffer
	for _, e := range entries {
		signer, ok := ParseKey(e.Value)
		if !ok {
			continue
		}
		line := bytes.TrimSuffix(ssh.MarshalAuthorizedKey(signer.PublicKey()), []byte("\n"))
		buf.Write(line)
		if name := strings.Join(strings.Fields(e.Name), " "); name != "" {
			buf.WriteString(" " + name)
		}
		buf.WriteByte('\n')
	}

	if buf.Len() == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, buf.Bytes()) {
		return nil
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// ReadPublicKeys returns the keys recorded by WritePublicKeys. A missing or
// unreadable file yields none; malformed lines are skipped.
func ReadPublicKeys(path string) []LockedKey {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []LockedKey
	for len(data) > 0 {
		pub, comment, _, rest, err := ssh.ParseAuthorizedKey(data)
		if err != nil {
			break
		}
		out = append(out, LockedKey{Name: comment, Key: pub})
		data = rest
	}
	return out
}
