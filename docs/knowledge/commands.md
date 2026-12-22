# Commands

## Overview

Commands are grouped by noun. All commands use `--vault <name>` to target a
specific vault (default: "default").

| Command | File | Description |
|---------|------|-------------|
| `secret add` | `cmd/add.go` | Add a secret (name + value) |
| `secret get` | `cmd/get.go` | Retrieve a secret (clipboard or stdout) |
| `secret list` | `cmd/list.go` | List/search entries with interactive selector |
| `secret remove` | `cmd/remove.go` | Remove a secret by name |
| `secret export` | `cmd/export.go` | Export secrets to a 0600 file (`-o`), inject into a subprocess (`--eval --`), or print with explicit `--print` |
| `secret import` | `cmd/import.go` | Import from .env or .csv files |
| `vault init` | `cmd/init.go` | Create a new encrypted vault |
| `vault list` | `cmd/vault_list.go` | List all vault names |
| `vault config` | `cmd/config.go` | View/set vault configuration |
| `vault sync` | `cmd/sync.go` | Git sync (commit + pull + push) |
| `vault passwd` | `cmd/passwd.go` | Change master password |
| `vault destroy` | `cmd/destroy.go` | Permanently delete a vault or all vaults |
| `ssh add` | `cmd/ssh_add.go` | Import a private key file into the vault (strips its passphrase), create `<file>.pub` if missing |
| `ssh list` | `cmd/ssh_list.go` | List vault keys with type and fingerprint |
| `ssh pubkey` | `cmd/ssh_pubkey.go` | Print public keys, or `--write` them as `~/.ssh/<file>.pub` (never overwrites) |
| `ssh env` | `cmd/ssh_env.go` | Print SSH_AUTH_SOCK/SSH_ASKPASS exports, write `~/.passman/askpass` |
| `ssh askpass` | `cmd/ssh_askpass.go` | SSH_ASKPASS implementation (vault lookup, terminal, or dialog) |
| `generate` | `cmd/generate.go` | Generate a random password |
| `unlock` | `cmd/unlock.go` | Verify the master password and cache it in the agent (fails if it cannot be cached) |
| `lock` | `cmd/lock.go` | Clear agent cached passwords |
| `upgrade` | `cmd/upgrade.go` | Install the latest GitHub release (newer only, signed checksums) |

The groups are defined in `cmd/secret.go`, `cmd/vault.go`, and `cmd/ssh.go`;
the hidden `_agent` daemon stays a root command. `_agent --ssh-socket <path>
--ssh-vault <path>` turns on the SSH agent (set by `agent.EnsureAgent`); the
vaults dir it scans for locked vaults is derived from `--ssh-vault`
(`<vaults dir>/<name>/vault.enc`).

The ping reply carries the agent's version (`Server.Version`, set from
`version` in `cmd/agent.go`). `ensureAgent` (`cmd/input.go`) passes
`agentOutdated` to `agent.EnsureAgent`, which stops an outdated agent
(`Client.Shutdown`: SIGTERM to the pid from the socket's peer credentials,
which works for every agent version) and starts a new one. `storeInAgent`
calls `ensureAgent` before every store, so any vault command replaces a stale
agent; `upgrade` restarts a running agent unconditionally (`restartAgent`).

## DRY Helpers

- `app.loadVault()` — unlock vault + load entries (used by get/list/add/remove/export/import)
- `app.saveAndSync()` — save vault + trigger auto-sync (used by add/remove/import/passwd)
- `cacheInAgent()` — best-effort cache after an unlock; `storeInAgent()` is the same but returns why caching failed (used by `unlock`)
- `copyToClipboard()` — copy to clipboard with auto-clear message
- `toEnvVar()` — convert entry name to SCREAMING_SNAKE_CASE
- `shellEscape()` — escape single quotes for shell safety
- `sshKeyEntries()` / `describeKey()` — find private keys in a vault, format `name type fingerprint`
- `ensurePublicKeyFile()` / `reportPublicKeyFile()` / `publicKeyFileName()` / `tildePath()` (`cmd/ssh_pubkey.go`) — create a missing `.pub` (0644) or compare an existing one, print the result, map `ssh/<file>` → `<file>.pub`
- `readPassword()` — terminal, then dialog (`app.GUIPassword`), then stdin line
- `attachTTY()` — askpass reopens `app.TTYPath` so prompts reach the terminal when stdin is redirected
- `newProgress()` — animated step indicator (`cmd/spinner.go`, used by `upgrade`): spinner → `✓`/`✗`, dim `│` between steps, plain output without a terminal

## Entry Model

```go
type Entry struct {
    Name  string `json:"name"`
    Value string `json:"value"`
}
```

Simple key-value. Name is case-insensitive for lookup. Value is the secret.

## Config Keys

| Key | Values | Default | Description |
|-----|--------|---------|-------------|
| `auto-sync` | `on`/`off` | `off` | Auto git sync after writes |
| `session-timeout` | minutes | `15` | Agent cache TTL (0 disables) |
| `git` | URL | empty | Git remote URL for the vault |
| `ssh-timeout` | minutes | `480` | How long the agent serves the vault's SSH keys (0 disables) |
| `ssh-confirm` | `on`/`off` | `on` | Dialog approval before SSH signatures |
| `ssh-confirm-grace` | seconds | `60` | Approval reuse window per (program, key); 0 asks every time |
| `ssh-confirm-max` | minutes | `60` | Hard cap for an approval the grace keeps extending; 0 disables sliding |
| `ssh-unlock-prompt` | `on`/`off` | `on` | Agent may ask to unlock this vault when ssh needs one of its keys while locked |

## Entry naming for SSH

- `ssh/<key file name>` — private keys imported by `ssh add` (any entry whose
  value parses as an unencrypted private key is served, whatever its name)
- `ssh/passphrase/<key file name>` — passphrase answered by `ssh askpass` for a
  file-based key
