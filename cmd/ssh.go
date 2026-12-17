package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rogerio/passman/internal/sshagent"
	"github.com/rogerio/passman/internal/vault"
	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
)

// sshKeyPrefix groups private keys in the vault; passphrases of file-based
// keys live under sshPassphrasePrefix + <key file name>.
const (
	sshKeyPrefix        = "ssh/"
	sshPassphrasePrefix = "ssh/passphrase/"
)

var sshCmd = &cobra.Command{
	Use:   "ssh",
	Short: "Use the vault as an SSH agent",
	Long: `Store SSH private keys in the vault and serve them to ssh through the
passman agent (SSH_AUTH_SOCK). Keys never leave the agent: ssh only receives
signatures, each one approved by you when ssh-confirm is on.

For the default vault, passman keeps one public key file per key in
~/.passman/ssh/ (e.g. ssh/id_ed25519 -> ~/.passman/ssh/id_ed25519.pub). Use
them as IdentityFile in ~/.ssh/config; 'ssh add' and 'ssh list' print the line.
While the vault is locked the agent still lists these keys and asks for the
master password on the first signature.

The agent also answers SSH_ASKPASS requests, supplying passphrases of
file-based keys from entries named ` + sshPassphrasePrefix + `<key file name>.`,
}

// sshKeyEntry pairs a vault entry with the signer parsed from it.
type sshKeyEntry struct {
	vault.Entry
	signer ssh.Signer
}

func sshKeyEntries(v *vault.Vault) []sshKeyEntry {
	var keys []sshKeyEntry
	for _, e := range v.Search("") {
		if signer, ok := sshagent.ParseKey(e.Value); ok {
			keys = append(keys, sshKeyEntry{Entry: e, signer: signer})
		}
	}
	return keys
}

func describeKey(name string, pub ssh.PublicKey) string {
	return fmt.Sprintf("%s  %s  %s", name, strings.TrimPrefix(pub.Type(), "ssh-"), ssh.FingerprintSHA256(pub))
}

// writesPublicKeys reports whether the current vault's SSH keys get public
// key files: only the vault the agent unlocks on demand does.
func (a *App) writesPublicKeys() bool {
	return a.SSHPublicKeyDir != "" && a.VaultPath == a.SSHUnlockVault
}

func (a *App) writePublicKeys(v *vault.Vault) {
	if !a.writesPublicKeys() {
		return
	}
	if err := sshagent.WritePublicKeys(a.SSHPublicKeyDir, v.Entries); err != nil {
		fmt.Fprintf(a.ErrOut, "Warning: could not update the SSH public key files: %v\n", err)
	}
}

// identityFiles maps entry names to the IdentityFile path ssh should use for
// them, shortened with ~ when under the home directory.
func (a *App) identityFiles(v *vault.Vault) map[string]string {
	out := make(map[string]string)
	if !a.writesPublicKeys() {
		return out
	}
	home, _ := os.UserHomeDir()
	for entry, file := range sshagent.PublicKeyFiles(v.Entries) {
		path := filepath.Join(a.SSHPublicKeyDir, file)
		if home != "" && strings.HasPrefix(path, home+string(filepath.Separator)) {
			path = "~" + strings.TrimPrefix(path, home)
		}
		out[entry] = path
	}
	return out
}

func init() {
	rootCmd.AddCommand(sshCmd)
}
