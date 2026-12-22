# Security

## Encryption

- AES-256-GCM (authenticated encryption)
- 32-byte key derived from password via Argon2id
- 12-byte random nonce per encryption (never reused)
- 16-byte random salt per key derivation

## Key Derivation

- Algorithm: Argon2id
- Parameters: time=3, memory=64 MiB, threads=4
- Output: 32-byte key

## File Security

- Vault files: `0600` (owner read/write only)
- Vault directories: `0700` (owner only)
- Atomic writes: write to `.tmp` then `rename()` — prevents corruption on crash
- Advisory flock: prevents concurrent writes from multiple processes

## Agent Security

- Unix domain socket at `~/.passman/agent.sock`
- Socket created with `umask(0077)` — eliminates TOCTOU race on permissions
- Passwords cached in memory with configurable TTL (default 15 minutes)
- Passwords zeroed on expiry, lock, or agent shutdown
- Agent auto-shuts down when all entries expire, unless it can unlock a vault
  on demand for SSH (then ssh must always find its socket)

## Agent Lifecycle

- `Stop` runs once (`sync.Once`), from the reaper, a signal (SIGINT/SIGTERM/
  SIGHUP), or tests; it zeroes secrets and removes both sockets
- `Start` returns only after `Stop` finished: the agent process exits as soon
  as `Start` returns, and returning earlier left a stale `ssh-agent.sock`
  behind (Go's listener `Close` unlinks only its own socket)
- `ssh env` (shell startup) starts the agent when it is down; a failure is a
  warning, never a broken shell

## SSH Agent

- Second Unix socket `~/.passman/ssh-agent.sock`, same umask protection
- Keys are loaded from a vault only after it was unlocked by the user (a
  successful `Store`) or through the on-demand unlock dialog
- Private keys never cross the socket: clients get `List` and `Sign` only;
  `Add`/`Remove`/`Lock` are rejected
- Signatures ask for approval by default (`ssh-confirm on`); the dialog names
  the requesting process (`LOCAL_PEERPID` on macOS, `SO_PEERCRED` on Linux)
  and the key. An approval is remembered for `ssh-confirm-grace` seconds
  (default 60) keyed by the peer's executable path and the key fingerprint —
  never by pid, never for unknown peers; a denial revokes it, lock/unload
  clears it. Each use restarts the grace, but never past `ssh-confirm-max`
  minutes (default 60) after the Allow click, so a program that keeps signing
  is asked again at least that often
- On-demand unlock loads keys only — it never caches the master password, so
  triggering the prompt cannot widen a client's access; prompts back off
  exponentially after cancellations (10 s → 15 min) **per vault** and can be
  disabled per vault with `ssh-unlock-prompt off`. Any vault under
  `~/.passman/vaults/` that holds SSH keys can be unlocked this way (not only
  the default one); the dialog always names the vault, the key, and the
  requesting process. The vault file must exist before a dialog is shown
- While a vault is locked the agent lists the public keys from its
  `ssh-keys.pub` (written by the agent after each load, 0600, git-ignored;
  public halves only). A signature with one of them opens the unlock dialog
  for the vault holding it; typing the password counts as that peer's
  approval (starts its grace). One dialog at a time (`unlockMu`); a request
  that finds the vault unlocked meanwhile still goes through the normal
  Deny/Allow confirmation. Keys no vault lists never trigger a dialog
- The list only reveals which public keys exist; a tampered list can at most
  make ssh offer a key the agent cannot sign with (sign looks up the loaded
  private key after the unlock), or open the unlock dialog of the vault it
  sits next to
- `ssh add` / `ssh pubkey --write` never overwrite an existing `.pub` file
  (they only compare and warn); file names come from entry names mapped to
  `[A-Za-z0-9._-]` with leading `.`/`-` stripped, so they stay in the target
  directory
- Dialog text is passed to `osascript` as an argument, never interpolated into
  the script (no AppleScript injection via key or process names)
- `ssh add` reads at most 64 KiB and zeroes the file bytes and passphrase
- `ssh askpass` never replays a vault passphrase for a "Bad passphrase" retry

## Self-Upgrade

- `passman upgrade` installs only prebuilt binaries from GitHub releases; it
  never builds from source or from `master`
- Trust anchor: an Ed25519 public key compiled into the binary
  (`internal/release.PublicKey`). CI signs `checksums.txt` with the matching
  seed (repository secret `RELEASE_SIGNING_KEY`); the workflow verifies the
  signature against the committed key before uploading. The seed is backed up
  outside the repository and never printed
- `upgrade` verifies the signature, then the SHA-256 of the downloaded binary
  against the signed list, before anything touches the installed binary. A
  compromised release page or download host cannot ship a binary without the
  signing key
- Asset names include the version (`passman_<version>_<os>_<arch>`), so a
  replayed older signed release cannot be presented as a newer tag
- Only newer versions (semver precedence) are installed — no downgrades to
  older, possibly vulnerable releases
- Download sizes are capped (release JSON 1 MiB, checksums 64 KiB,
  signature 1 KiB, binary 200 MiB); the binary is written to a temp file in
  the destination directory and renamed atomically, so a failed or rejected
  upgrade leaves the old binary intact
- A running agent is restarted from the new binary after an upgrade, and any
  vault command replaces an agent older than itself, so fixes in the agent
  (it holds the SSH keys) take effect without a reboot. The agent is stopped
  with SIGTERM, which zeroes its secrets; its pid comes from the kernel (peer
  credentials of the 0600 socket), not from the agent's reply
- Workflow actions are pinned to commit SHAs and checkout does not persist
  credentials
- Key rotation: the next release must still be signed with the old key, since
  installed binaries only trust the key they were built with

## Memory Safety

- `vault.ZeroBytes()` zeros password, key, and plaintext byte slices after use
- Deferred zeroing ensures cleanup even on error paths
- Go GC limitation: copies of data may remain in heap (documented trade-off)

## Clipboard

- Auto-clears after 30 seconds
- Only clears if current clipboard content still matches the copied secret

## Error Handling

- Decryption errors are opaque: "wrong password or corrupted data"
- No secrets exposed in error messages or logs
- Invalid passwords don't reveal whether the vault exists or is corrupted

## Input Validation

- Passwords: minimum 8 characters if non-empty, empty is allowed
- Import files: 10 MB size limit
- File extensions: only `.csv` and `.env` accepted for import
- Config values: validated before writing
- Env var names: sanitized to `[A-Z0-9_]` only

## Shell Escaping

- `secret export` never writes values to stdout unless `--print` is passed; it needs an
  explicit destination (`--output` file at 0600, `--eval -- cmd`, or `--print`). `--help`/`-h`
  and unknown flags return before the vault is unlocked (`DisableFlagParsing` is set, so the
  command parses its own args in `parseExportArgs`)
- Export values are single-quoted with proper escaping
- Prevents shell injection via secret values
- Format: `export KEY='value'` with `'` escaped as `'"'"'`

## Git Sync

- Only `vault.enc` (encrypted) and `config.json` are committed; `.gitignore`
  excludes `*.lock`, `*.tmp` and `ssh-keys.pub` (`Sync` appends missing rules
  to repos created by older versions)
- Vault commits are never GPG-signed (`-c commit.gpgsign=false`), so background
  sync cannot hang on a passphrase prompt; `GIT_TERMINAL_PROMPT=0`
- Branch is always `main`; `Sync` pushes first and only pulls (rebase) when
  the push is rejected, so a routine sync costs one SSH connection
- Master password never leaves the local machine
- Remote only ever sees encrypted data
