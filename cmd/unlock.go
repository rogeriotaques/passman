package cmd

import (
	"fmt"

	"github.com/rogerio/passman/internal/vault"
	"github.com/spf13/cobra"
)

var unlockCmd = &cobra.Command{
	Use:   "unlock",
	Short: "Unlock a vault and cache its master password in the agent",
	Long: `Ask for the master password, verify it against the vault, and cache it in
the background agent for the vault's session-timeout. Commands that follow do
not prompt again until the session expires or 'passman lock' runs.

Exits non-zero when the password is wrong or cannot be cached (agent not
reachable, session-timeout 0), so it is safe to chain: unlock && script.
Status messages go to stderr; nothing is printed to stdout.`,
	Example: `  passman unlock
  passman --vault work unlock && ./deploy.sh`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		store := &vault.Store{Path: app.VaultPath, KDFParams: app.KDFParams}
		if !store.Exists() {
			return vault.ErrVaultNotFound
		}
		name := currentVaultName()
		if isNoPassword() {
			fmt.Fprintf(app.ErrOut, "Vault %q has no password; nothing to unlock.\n", name)
			return nil
		}
		if app.SocketPath == "" {
			return errAgentNotConfigured
		}
		if loadSessionTimeout() <= 0 {
			return errSessionCacheOff
		}

		password, err := getPassword()
		if err != nil {
			return err
		}
		defer vault.ZeroBytes(password)
		if _, err := store.Load(password); err != nil {
			return err
		}
		if err := storeInAgent(password); err != nil {
			return fmt.Errorf("vault unlocked but the password could not be cached: %w", err)
		}
		fmt.Fprintf(app.ErrOut, "Vault %q unlocked for %d minutes.\n", name, int(loadSessionTimeout().Minutes()))
		return nil
	},
}

func currentVaultName() string {
	if vaultName == "" {
		return "default"
	}
	return vaultName
}

func init() {
	rootCmd.AddCommand(unlockCmd)
}
