package cmd

import (
	"fmt"

	"github.com/rogerio/passman/internal/vault"
	"github.com/spf13/cobra"
)

var sshListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the SSH keys stored in the vault",
	Long: `Show the name, type, and fingerprint of every private key in the vault, and
for the default vault the public key file to use as IdentityFile in
~/.ssh/config. Unlocking the vault also loads these keys into the running
agent and refreshes the public key files.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		v, _, password, err := app.loadVault()
		if err != nil {
			return err
		}
		defer vault.ZeroBytes(password)

		app.writePublicKeys(v)
		keys := sshKeyEntries(v)
		if len(keys) == 0 {
			fmt.Fprintln(app.Out, "No SSH keys in the vault. Import one with: passman ssh add <key-file>")
			return nil
		}
		files := app.identityFiles(v)
		for _, k := range keys {
			fmt.Fprintln(app.Out, describeKey(k.Name, k.signer.PublicKey()))
			if path, ok := files[k.Name]; ok {
				fmt.Fprintf(app.Out, "  IdentityFile %s\n", path)
			}
		}
		return nil
	},
}

func init() {
	sshCmd.AddCommand(sshListCmd)
}
