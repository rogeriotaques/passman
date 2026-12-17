# Tech Stack

## Language

- Go 1.25+
- Single binary, no runtime dependencies

## Dependencies

| Package | Purpose |
|---------|---------|
| `github.com/spf13/cobra` | CLI command framework |
| `github.com/atotto/clipboard` | System clipboard access |
| `golang.org/x/crypto` | Argon2id key derivation; `ssh` and `ssh/agent` for the SSH agent |
| `golang.org/x/term` | Terminal raw mode, password reading |
| `golang.org/x/sys` | Peer process lookup on the SSH agent socket |

## Crypto

- **Encryption**: AES-256-GCM (authenticated encryption with associated data)
- **Key derivation**: Argon2id (time=3, memory=64 MiB, threads=4, key=32 bytes)
- **Randomness**: `crypto/rand` (CSPRNG) for salts (16 bytes), nonces (12 bytes), passwords
- **Vault format version**: 2 (JSON envelope with KDF params, nonce, ciphertext)

## Versioning

- Semver, single source of truth: `VERSION` file at the repository root
- `main.go` embeds the file (`//go:embed`) and calls `cmd.SetVersion`; the default `dev` is only a fallback
- Bump `VERSION` before a release. Publishing the GitHub release `v<VERSION>` runs `.github/workflows/release.yml`, which builds `passman_<version>_<os>_<arch>` (darwin/linux × amd64/arm64, `CGO_ENABLED=0`), `checksums.txt` and its Ed25519 signature `checksums.txt.sig`, and uploads them
- `passman upgrade` reads the latest release from the GitHub API and compares versions with `compareVersions` (semver precedence, `cmd/version.go`); it only ever installs a newer version
- The value is validated as strict semver (`MAJOR.MINOR.PATCH`, optional pre-release/build) at startup, by the release workflow (tag must equal `v<VERSION>`), and by `TestRepoVersionFile_IsSemver`. An invalid or empty `VERSION` stops the binary with an error.

## Architecture

```
main.go              → entrypoint
cmd/                 → CLI commands (cobra), test helpers, input handling
internal/
  agent/             → Session caching daemon (Unix socket) + SSH agent listener
  clipboard/         → Clipboard copy with auto-clear
  crypto/            → AES-256-GCM + Argon2id
  generate/          → Password generation
  importer/          → .env and CSV parsers
  prompt/            → Graphical dialogs (osascript on macOS, ssh-askpass elsewhere)
  release/           → Release signing key, checksum signing/verification, asset names
  selector/          → Interactive terminal selector (ANSI + raw mode)
  sshagent/          → Vault-backed SSH agent keyring (agent.ExtendedAgent)
  sync/              → Git operations and config
  vault/             → Vault/Entry types, CRUD, encrypted file I/O
tools/release/       → `keygen` / `sign` / `verify` helper used by the release workflow
```

## Storage

- Vault files: `~/.passman/vaults/<name>/vault.enc`
- Config files: `~/.passman/vaults/<name>/config.json`
- SSH public key list: `~/.passman/vaults/<name>/ssh-keys.pub` (authorized_keys format, comment = entry name, written by the agent, git-ignored; for the agent's locked listing only — ssh never reads it)
- ssh's own public key files stay in `~/.ssh/<file>.pub` (`ssh add` creates a missing one, `ssh pubkey --write` restores them)
- Agent socket: `~/.passman/agent.sock`
- SSH agent socket: `~/.passman/ssh-agent.sock`
- SSH_ASKPASS helper: `~/.passman/askpass`
