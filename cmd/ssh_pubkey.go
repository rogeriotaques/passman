package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rogerio/passman/internal/vault"
	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
)

var sshPubkeyCmd = &cobra.Command{
	Use:   "pubkey [key-name]",
	Short: "Print or write the public keys of the vault's SSH keys",
	Long: `Print the public key (authorized_keys format) of every SSH key in the vault,
or of one key. The "` + sshKeyPrefix + `" prefix of the name is optional.

With --write, save each one as ~/.ssh/<file>.pub, where <file> is the entry
name without the "` + sshKeyPrefix + `" prefix: the public half ssh expects next to
IdentityFile ~/.ssh/<file>. Use it on a new machine, or after deleting the
.pub files. Existing files are never overwritten.`,
	Example: `  passman ssh pubkey
  passman ssh pubkey id_ed25519 | pbcopy
  passman ssh pubkey --write
  passman --vault work ssh pubkey --write`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		write, _ := cmd.Flags().GetBool("write")
		dir, _ := cmd.Flags().GetString("dir")

		v, _, password, err := app.loadVault()
		if err != nil {
			return err
		}
		defer vault.ZeroBytes(password)

		keys := sshKeyEntries(v)
		if len(args) == 1 {
			keys = filterKeys(keys, args[0])
			if len(keys) == 0 {
				return fmt.Errorf("no SSH key named %q in the vault", args[0])
			}
		}
		if len(keys) == 0 {
			fmt.Fprintln(app.ErrOut, "No SSH keys in the vault. Import one with: passman ssh add <key-file>")
			return nil
		}

		if !write {
			for _, k := range keys {
				fmt.Fprint(app.Out, string(authorizedKeyLine(k.signer.PublicKey(), k.Name)))
			}
			return nil
		}

		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			dir = filepath.Join(home, ".ssh")
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		for _, k := range keys {
			file := publicKeyFileName(k.Name)
			if file == "" {
				fmt.Fprintf(app.ErrOut, "Skipped %s: its name cannot be used as a file name.\n", k.Name)
				continue
			}
			path := filepath.Join(dir, file)
			status, err := ensurePublicKeyFile(path, k.signer.PublicKey(), k.Name)
			if err != nil {
				return err
			}
			reportPublicKeyFile(path, k.Name, status)
		}
		return nil
	},
}

// filterKeys keeps the key named name, with or without the ssh/ prefix.
func filterKeys(keys []sshKeyEntry, name string) []sshKeyEntry {
	for _, k := range keys {
		if strings.EqualFold(k.Name, name) || strings.EqualFold(k.Name, sshKeyPrefix+name) {
			return []sshKeyEntry{k}
		}
	}
	return nil
}

func authorizedKeyLine(pub ssh.PublicKey, comment string) []byte {
	line := bytes.TrimSuffix(ssh.MarshalAuthorizedKey(pub), []byte("\n"))
	if comment = strings.Join(strings.Fields(comment), " "); comment != "" {
		line = append(line, " "+comment...)
	}
	return append(line, '\n')
}

// publicKeyFileName maps an entry to the .pub file ssh pairs with
// IdentityFile ~/.ssh/<entry without ssh/>: "ssh/id_ed25519" →
// "id_ed25519.pub". Characters other than letters, digits, '.', '_' and '-'
// become '-'; "" when nothing usable is left.
func publicKeyFileName(entryName string) string {
	name := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		}
		return '-'
	}, strings.TrimPrefix(entryName, sshKeyPrefix))
	name = strings.TrimLeft(name, ".-")
	if name == "" {
		return ""
	}
	return name + ".pub"
}

type pubFileStatus int

const (
	pubFileCreated pubFileStatus = iota
	pubFileUpToDate
	pubFileMismatch
)

// ensurePublicKeyFile writes pub to path unless the file exists; an existing
// file is never replaced, only compared.
func ensurePublicKeyFile(path string, pub ssh.PublicKey, comment string) (pubFileStatus, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		existing, _, _, _, perr := ssh.ParseAuthorizedKey(data)
		if perr == nil && bytes.Equal(existing.Marshal(), pub.Marshal()) {
			return pubFileUpToDate, nil
		}
		return pubFileMismatch, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	if err := os.WriteFile(path, authorizedKeyLine(pub, comment), 0644); err != nil {
		return 0, fmt.Errorf("write %s: %w", path, err)
	}
	return pubFileCreated, nil
}

func reportPublicKeyFile(path, name string, status pubFileStatus) {
	shown := tildePath(path)
	switch status {
	case pubFileCreated:
		fmt.Fprintf(app.Out, "Public key file: %s (created)\n", shown)
	case pubFileUpToDate:
		fmt.Fprintf(app.Out, "Public key file: %s\n", shown)
	case pubFileMismatch:
		fmt.Fprintf(app.ErrOut, "Warning: %s holds a different key, so ssh will not pick %s from the agent.\n", shown, name)
		fmt.Fprintf(app.ErrOut, "Replace it with: passman ssh pubkey %s > %s\n", name, shown)
	}
}

func tildePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~/" + rest
	}
	return path
}

func init() {
	sshPubkeyCmd.Flags().Bool("write", false, "save each key as ~/.ssh/<name>.pub (never overwrites)")
	sshPubkeyCmd.Flags().String("dir", "", "directory for --write (default ~/.ssh)")
	sshCmd.AddCommand(sshPubkeyCmd)
}
