```
 ██████╗  █████╗ ███████╗███████╗███╗   ███╗ █████╗ ███╗   ██╗
 ██╔══██╗██╔══██╗██╔════╝██╔════╝████╗ ████║██╔══██╗████╗  ██║
 ██████╔╝███████║███████╗███████╗██╔████╔██║███████║██╔██╗ ██║
 ██╔═══╝ ██╔══██║╚════██║╚════██║██║╚██╔╝██║██╔══██║██║╚██╗██║
 ██║     ██║  ██║███████║███████║██║ ╚═╝ ██║██║  ██║██║ ╚████║
 ╚═╝     ╚═╝  ╚═╝╚══════╝╚══════╝╚═╝     ╚═╝╚═╝  ╚═╝╚═╝  ╚═══╝
```

Manage secrets from your terminal.

Passman stores secrets and credentials to be used as environment variables for applications
in an AES-256-GCM encrypted vault with Argon2id key derivation. It supports multiple vaults,
clipboard integration, git sync, and import/export.

## Quick start

Commands are grouped by noun: `secret` for entries, `vault` for the vault itself.

```bash
# Create a vault (vault-name is optional, defaults to default)
passman vault init [vault-name]

# Add a secret
passman secret add [secret-name] [--vault vault-name]

# Retrieve a secret
passman secret get [secret-name] [--vault vault-name]

# List secret names
passman secret list [query...] [--all] [--vault vault-name]

# List all vaults
passman vault list

# Remove a secret by its name
passman secret remove [secret-name] [--vault vault-name]

# Generate a random password
passman generate [--length <n>] [--no-symbols]

# Export secrets to a .env file or inject them into a command (never prints by default)
passman secret export [secret-name] [--vault vault-name] (-o <file> [--force] | --eval -- <command...> | --print [--eval])

# Import a CSV or .env file
passman secret import file.csv|.env [--vault vault-name] [--replace]

# View or update vault configuration
passman vault config [[key] value]

# Sync/backup the vault with its remote
passman vault sync [--vault vault-name]

# Change the vault password
passman vault passwd [--vault vault-name]

# Use the vault as an SSH agent
passman ssh add <private-key-file> [--name NAME]   # keeps/creates <file>.pub next to it
passman ssh list
passman ssh pubkey [key-name] [--write]            # print keys, or restore ~/.ssh/*.pub
eval "$(passman ssh env)"      # SSH_AUTH_SOCK + SSH_ASKPASS, put it in your shell rc

# Unlock a vault ahead of scripts (caches the master password in the agent)
passman unlock [--vault vault-name] && ./some-script

# Clear cached passwords and SSH keys from the agent
passman lock

# Permanently delete a vault (or all vaults)
passman vault destroy [--vault vault-name]

# Upgrade passman to the latest GitHub release (signed, never downgrades)
passman upgrade
```

Vaults are stored as `~/.passman/vaults/<name>/vault.enc`.

## SSH keys

Passman can replace `ssh-agent` (or 1Password's agent): private keys live in
the vault, and ssh only ever gets signatures. Your `~/.ssh/config` doesn't
change.

```bash
passman ssh add ~/.ssh/id_ed25519      # works with --vault too: keys can live in any vault
eval "$(passman ssh env)"              # once in ~/.zshrc or ~/.bashrc
ssh -T git@github.com                  # check it works through passman
rm ~/.ssh/id_ed25519                   # after a backup
```

**Keep `~/.ssh/id_ed25519.pub`.** ssh uses the public key file to pick the right
key from the agent (`IdentityFile`, `IdentitiesOnly`), as with any agent.
`passman ssh add` creates it when it's missing. On a new machine,
`passman ssh pubkey --write` puts the files back from the vault.

Locked vaults still show their keys to ssh. When ssh needs a signature, a dialog
names the vault, the key and the program asking. Typing that vault's master
password unlocks it and approves the signature. Cancelling it makes ssh report
`agent refused operation`. Keys can be spread across vaults: only the vault
holding the key the server accepts asks for its password. See
[docs/DOCS.md](docs/DOCS.md#ssh-agent) for timeouts, approvals, and the full
rules.

## Install

Download the binary for your platform from the [latest release](https://github.com/rogeriotaques/passman/releases/latest) (`passman_<version>_<os>_<arch>`), or build from source:

```bash
go build -o passman .
```

The version comes from the `VERSION` file at the repository root and is embedded at build time. To ship a release, bump that file and publish a GitHub release for the matching `v<VERSION>` tag; CI builds, signs and uploads the binaries (see `docs/DOCS.md`, "Releasing").

Move the binary somewhere in your `$PATH`:

```bash
mv passman /usr/local/bin/
```

## Features

- AES-256-GCM encrypted vault with Argon2id key derivation
- Clipboard integration with 30-second auto-clear
- Cryptographically secure password generation
- Git-based vault backup and sync across devices
- Background auto-sync on vault changes
- Shell integration — inject secrets as environment variables
- Import from .env files and CSV
- Export to .env files (never printed to the terminal unless `--print` is passed)
- Multiple named vaults
- Case-insensitive entry lookup
- Session caching via background agent
- SSH agent — keys live in the vault, ssh gets signatures only, each approved by a dialog
- Works with your existing `~/.ssh/config`: public key files stay in `~/.ssh`
- Locked vaults still list their SSH keys; the first signature asks to unlock the vault that holds the key
- SSH_ASKPASS helper — answers key passphrase prompts from the vault
- Self-upgrading from signed GitHub releases via `passman upgrade`
- Single binary, no external dependencies at runtime

## Security

- **Encryption**: AES-256-GCM (authenticated encryption)
- **Key derivation**: Argon2id (time=3, memory=64 MiB, threads=4)
- **Random generation**: `crypto/rand` (CSPRNG) for all randomness — salts, nonces, passwords
- **File permissions**: Vault file created with `0600`, directories with `0700`
- **Clipboard**: Auto-clears after 30 seconds
- **Agent**: Unix sockets with `0600` permissions, umask-protected creation
- **SSH**: private keys never leave the agent; every signature asks for approval by default
- **Atomic writes**: vault written to temp file then renamed
- **File locking**: advisory flock prevents concurrent writes
- **Memory zeroing**: passwords, keys, and plaintext zeroed after use
- **Error opacity**: Decryption errors don't distinguish wrong password from corruption

## Development

Run all tests:

```bash
go test ./...
```

See [docs/DOCS.md](docs/DOCS.md) for full command reference.

## License

MIT
