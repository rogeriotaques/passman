package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	gosync "sync"

	"github.com/rogerio/passman/internal/clipboard"
	"github.com/rogerio/passman/internal/crypto"
	"github.com/rogerio/passman/internal/prompt"
	psync "github.com/rogerio/passman/internal/sync"
	"github.com/rogerio/passman/internal/vault"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

type App struct {
	VaultPath string
	// SocketPath is the agent's control socket; SSHSocketPath is where it
	// serves the SSH agent protocol. SSHUnlockVault is the vault the agent
	// offers to unlock when an SSH client finds no keys loaded.
	SocketPath     string
	SSHSocketPath  string
	SSHUnlockVault string
	// SSHPublicKeyDir holds one public key file per SSH key of SSHUnlockVault,
	// for use as IdentityFile in ~/.ssh/config.
	SSHPublicKeyDir string
	// AskpassPath is the SSH_ASKPASS helper written by `ssh env`.
	AskpassPath string
	In          io.Reader
	Out         io.Writer
	ErrOut      io.Writer
	Clipboard   clipboard.Clipboard
	// Prompter reaches the user through dialogs when there is no terminal.
	Prompter prompt.Prompter
	// GUIPassword lets readPassword fall back to Prompter when stdin is not a
	// terminal, instead of reading a line from stdin. TTYPath is the
	// controlling terminal askpass attaches to when stdin is redirected.
	GUIPassword bool
	TTYPath     string
	KDFParams   crypto.KDFParams
	Interactive bool
	// AutoStartAgent lets a command start the background agent when it is not
	// running. Tests disable it to avoid re-executing the test binary.
	AutoStartAgent bool
	wg             gosync.WaitGroup
}

func (a *App) Wait() {
	a.wg.Wait()
}

func (a *App) backgroundSync() {
	vaultDir := filepath.Dir(a.VaultPath)

	cfg, err := psync.LoadConfig(vaultDir)
	if err != nil || !cfg.AutoSync {
		return
	}

	if !psync.IsRepo(vaultDir) {
		return
	}

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		if err := psync.Sync(vaultDir); err != nil {
			fmt.Fprintf(a.ErrOut, "Warning: auto-sync failed: %v\n", err)
		}
	}()
}

func (a *App) loadVault() (*vault.Vault, *vault.Store, []byte, error) {
	store := &vault.Store{Path: a.VaultPath, KDFParams: a.KDFParams}
	if !store.Exists() {
		return nil, nil, nil, vault.ErrVaultNotFound
	}
	password, err := getPassword()
	if err != nil {
		return nil, nil, nil, err
	}
	v, err := store.Load(password)
	if err != nil {
		vault.ZeroBytes(password)
		return nil, nil, nil, err
	}
	cacheInAgent(password)
	return v, store, password, nil
}

func (a *App) saveAndSync(store *vault.Store, v *vault.Vault, password []byte) error {
	if err := store.Save(v, password); err != nil {
		return err
	}
	// Re-announce the vault so a running agent reloads its SSH keys; update
	// the public key files here too, in case no agent is running.
	cacheInAgent(password)
	a.writePublicKeys(v)
	a.backgroundSync()
	return nil
}

var app = &App{
	In:             os.Stdin,
	Out:            os.Stdout,
	ErrOut:         os.Stderr,
	AutoStartAgent: true,
}

const bannerArt = `
 ██████╗  █████╗ ███████╗███████╗███╗   ███╗ █████╗ ███╗   ██╗
 ██╔══██╗██╔══██╗██╔════╝██╔════╝████╗ ████║██╔══██╗████╗  ██║
 ██████╔╝███████║███████╗███████╗██╔████╔██║███████║██╔██╗ ██║
 ██╔═══╝ ██╔══██║╚════██║╚════██║██║╚██╔╝██║██╔══██║██║╚██╗██║
 ██║     ██║  ██║███████║███████║██║ ╚═╝ ██║██║  ██║██║ ╚████║
 ╚═╝     ╚═╝  ╚═╝╚══════╝╚══════╝╚═╝     ╚═╝╚═╝  ╚═╝╚═╝  ╚═══╝
`

func bannerText() string {
	return bannerArt + " Manage secrets from your terminal • v" + version + "\n"
}

var rootCmd = &cobra.Command{
	Use:               "passman",
	Short:             "Manage secrets from your terminal",
	Long:              bannerText(),
	Version:           version,
	CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	SilenceUsage:      true,
	SilenceErrors:     true,
}

var vaultName string

func init() {
	rootCmd.PersistentFlags().StringVar(&vaultName, "vault", "", "vault name (default: \"default\")")
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if app.VaultPath == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			baseDir := filepath.Join(home, ".passman")

			name := vaultName
			if name == "" {
				name = "default"
			}
			app.VaultPath = vaultPathFor(baseDir, name)
			if app.SocketPath == "" {
				app.SocketPath = filepath.Join(baseDir, "agent.sock")
				app.SSHSocketPath = filepath.Join(baseDir, "ssh-agent.sock")
				app.SSHUnlockVault = vaultPathFor(baseDir, "default")
				app.SSHPublicKeyDir = filepath.Join(baseDir, "ssh")
				app.AskpassPath = filepath.Join(baseDir, "askpass")
			}
		}
		if app.Clipboard == nil {
			app.Clipboard = &clipboard.SystemClipboard{}
		}
		if app.Prompter == nil {
			app.Prompter = prompt.System()
		}
		if app.TTYPath == "" {
			app.TTYPath = "/dev/tty"
		}
		if f, ok := app.Out.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			app.Interactive = true
		}
		return nil
	}
}

func vaultPathFor(baseDir, name string) string {
	return filepath.Join(baseDir, "vaults", name, "vault.enc")
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(app.ErrOut, formatError(err))
		os.Exit(1)
	}
	app.Wait()
}

func formatError(err error) string {
	msg := err.Error()
	if len(msg) == 0 {
		return msg
	}
	return strings.ToUpper(msg[:1]) + msg[1:]
}
