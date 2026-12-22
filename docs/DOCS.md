# Passman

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
passman secret list [query...] [--vault vault-name]

# Remove a secret by its name
passman secret remove [secret-name] [--vault vault-name]

# Export secrets to a file or inject them into a command (never prints by default)
passman secret export [secret-name] [--vault vault-name] (-o <file> [--force] | --eval -- <command...> | --print [--eval])

# Import a CSV or .env file
passman secret import file.csv|.env [--vault vault-name] [--replace]

# List all vaults
passman vault list

# View or update vault configuration
passman vault config [[key] value]

# Sync the vault with its remote
passman vault sync [--vault vault-name]

# Change the vault password
passman vault passwd [--vault vault-name]

# Permanently delete a vault (or all vaults)
passman vault destroy [--vault vault-name]

# Generate a random password (no vault needed)
passman generate [--length <n>] [--no-symbols]

# Use the vault as an SSH agent: import keys, list them, wire ssh to passman
passman ssh add <private-key-file> [--name NAME] [--vault vault-name]
passman ssh list [--vault vault-name]
passman ssh pubkey [key-name] [--write [--dir DIR]] [--vault vault-name]
eval "$(passman ssh env)"

# Unlock a vault for scripts (cache the master password in the agent)
passman unlock [--vault vault-name] && ./some-script

# Immediately lock the background agent and clear cached passwords and SSH keys
passman lock

# Upgrade passman to the latest version
passman upgrade
```

Vaults are stored as `~/.passman/vaults/<name>/vault.enc`.

## Command overview

| Group | Commands |
| ----- | -------- |
| `passman secret` | `add`, `get`, `list`, `remove`, `export`, `import` |
| `passman vault` | `init`, `list`, `passwd`, `config`, `sync`, `destroy` |
| `passman ssh` | `add`, `list`, `pubkey`, `env`, `askpass` |
| `passman` | `generate`, `unlock`, `lock`, `upgrade` |

## Commands

### secret add

Add a new secret to the vault. You will be prompted for the value.

```bash
passman secret add github
passman secret add github --vault work
```

---

### secret get

Retrieve a secret by its name. The value is copied to the clipboard and
automatically cleared after 30 seconds.

```bash
passman secret get github
passman secret get github --vault work

# Print the value instead of copying it
passman secret get github --print
```

---

### secret list

List and query vault entries.

Without arguments, shows the first 20 entries. With arguments, performs a
multi-token search across entry names. All tokens must match (case-insensitive)
for an entry to appear.

When searching, results are shown as an interactive selector — use arrow keys
to navigate and `ENTER` to retrieve the selected secret. If only one entry matches,
it is auto-selected. When piped, output is plain text (one name per line).

```bash
# List 20 first entries with interactive selector
passman secret list

# Print all entry names as plain text (no selector, no truncation)
passman secret list --all
passman secret list -a

# List entries matching a search query with interactive selector
passman secret list github
passman secret list alice@ github

# List 20 first entries from the work vault with interactive selector
passman secret list --vault work
```

---

### secret remove

Permanently remove a secret from the vault by name.

```bash
# Remove the entry from the default vault
passman secret remove secret-name

# Remove the entry from the work vault
passman secret remove secret-name --vault work
```

---

### secret export

Export entries as shell variables to a file, or inject them into a command with `--eval`.
Secret values are **never written to stdout unless `--print` is passed**, so a bare
`passman secret export` (or a mistyped flag) cannot leak secrets into the terminal,
scrollback, or an agent's transcript. `--help`/`-h` only shows usage and never unlocks the vault.

```bash
passman secret export github -o .env                    # write KEY='value' lines, mode 0600
passman secret export github --vault work -o .env --force   # overwrite an existing file
passman secret export github [--vault work] --eval -- ./deploy.sh
eval "$(passman secret export github --eval --print)"   # explicit opt-in to stdout
```

| Flag | Meaning |
|------|---------|
| `-o, --output <file>` | Write to `<file>` (atomic, mode 0600). Refuses to overwrite unless `--force` |
| `-f, --force` | Overwrite an existing `--output` file |
| `--eval -- <command...>` | Run the command with the secrets injected into its environment |
| `-p, --print` | Print values to stdout; with `--eval`, as `export KEY='value'` statements |

Exactly one destination (`--output`, `--eval -- <command>`, or `--print`) is required.
Unknown flags and extra arguments are rejected before the vault is unlocked.

Entry names are converted to `SCREAMING_SNAKE_CASE`. With `--eval -- <command>`, existing
environment variables are preserved, and new ones are injected on top.

---

### secret import

Import secrets into the vault.

```bash
# Import an .env file into the default vault
passman secret import .env

# Import a CSV file into the work vault
passman secret import file.csv --vault work

# Import and replace duplicate values
passman secret import file.csv --vault work --replace
```

---

### vault init

Create a new encrypted vault. You will be prompted for a master password
(minimum 8 characters) with confirmation. If not provided, the vault is
created without password.

```bash
# Creates the default vault
passman vault init

# Creates a vault called "work"
passman vault init work

# Creates the default vault and initializes the git repository to sync/backup
passman vault init --git
```

| Flag | Description |
| ---- | ----------- |
| `--git` | Initialize a git repository for vault sync |

With `--git`, you are optionally prompted for a remote URL. All git-based
repositories are supported.

---

### vault list

List all vaults found under `~/.passman/vaults/`.

```bash
passman vault list
```

---

### vault config

View or update vault configuration.

```bash
# List all configuration values
passman vault config

# Show one setting
passman vault config session-timeout

# Set a value
passman vault config session-timeout 30
```

| Key | Values | Default | Description |
| --- | ------ | ------- | ----------- |
| `auto-sync` | `on` / `off` | `off` | Automatically sync after writes |
| `session-timeout` | minutes | `15` | Minutes before cached password expires (0 to disable) |
| `git` | set `git@github.com:user/vault.git` | | Set the git remote for the vault (initialises the repository on branch `main` if needed) |
| `ssh-timeout` | minutes | `480` | Minutes the agent serves this vault's SSH keys after an unlock; each unlock restarts the count (0 disables SSH keys for the vault) |
| `ssh-confirm` | `on` / `off` | `on` | Ask for approval (dialog) before SSH signatures |
| `ssh-confirm-grace` | seconds | `60` | After an approval, the same program may use the same key without asking for this long (0 asks every time) |
| `ssh-confirm-max` | minutes | `60` | Each use restarts the grace period, but an approval never lasts longer than this (0: the grace counts from the approval only) |
| `ssh-unlock-prompt` | `on` / `off` | `on` | Let the agent offer to unlock this vault (dialog) when ssh needs one of its keys while it is locked |

---

### vault sync

Passman can sync the encrypted vault via git, allowing you to share it across
machines. Sync the vault with its git remote (commit + pull + push). The vault must have
been initialized with `--git`.

```bash
# Sync the default vault
passman vault sync

# Sync the work vault
passman vault sync --vault work
```

```bash
# Initialize with git support
passman vault init --git

# Set a remote (if not done during init)
passman vault config git git@github.com:user/vault.git

# Manual sync
passman vault sync

# Enable auto-sync after every write (add, remove, import)
passman vault config auto-sync on
```

Only the encrypted `vault.enc` file is committed. Your master password never
leaves the local machine.

---

### vault passwd

Change the vault master password. You will be prompted for the current
password, then a new password (minimum 8 characters) with confirmation. The
vault is decrypted with the old password and re-encrypted with the new one.
Any cached password in the agent is cleared. Empty passwords are valid.

```bash
passman vault passwd
```

---

### vault destroy

Permanently delete a vault or all vaults. You will be prompted to type
`yes` to confirm the operation.

```bash
# Destroy a specific vault
passman vault destroy --vault work

# Destroy all vaults
passman vault destroy
```

Without `--vault`, all vaults are deleted. This operation is irreversible.

---

### generate

Generate a cryptographically random password. The password is guaranteed to
contain at least one character from each enabled class (uppercase, lowercase,
digits, symbols).

```bash
# Generate a random password
passman generate

# Generate a random password with custom length
passman generate --length 32

# Generate a random password with no symbols
passman generate --no-symbols
```

---

### ssh add

Import an SSH private key file into the vault so the agent can serve it. A
passphrase-protected file is decrypted (you are asked for its passphrase) and
stored without it: the vault's encryption protects it from here on. The file
itself is left untouched; delete it once you have a backup.

```bash
# Stored as ssh/id_ed25519
passman ssh add ~/.ssh/id_ed25519

# Custom entry name
passman ssh add ~/.ssh/aws.pem --name ssh/aws-prod
```

The command prints the key's fingerprint and public key line, and makes sure
the public key file next to the key exists (`<file>.pub`, e.g.
`~/.ssh/id_ed25519.pub`). ssh uses that file to pick the key from the agent, so
**keep it and delete only the private key** once you have a backup:

```text
Added ssh/id_ed25519  ed25519  SHA256:...
Public key: ssh-ed25519 AAAA...
Public key file: ~/.ssh/id_ed25519.pub
The agent serves this key once the vault is unlocked. Keep ~/.ssh/id_ed25519.pub: ssh uses it to pick this key.
After backing it up, you can delete the private key: rm ~/.ssh/id_ed25519
```

- A missing `.pub` file is created (`0644`, comment = entry name), shown as
  `(created)`.
- An existing one is never rewritten. If it holds a different key, a warning
  says so and shows the command that fixes it.

Supported key types: ed25519, RSA, ECDSA (anything `ssh.MarshalPrivateKey`
understands). Files larger than 64 KiB are rejected.

---

### ssh list

Show the name, type, and fingerprint of every private key in the vault.
Unlocking the vault for this command also (re)loads the keys into the running
agent.

```bash
passman ssh list
```

---

### ssh pubkey

Print the public key of every SSH key in the vault (authorized_keys format,
comment = entry name), or of one key. The `ssh/` prefix of the name is
optional.

```bash
passman ssh pubkey                       # all keys of the default vault
passman ssh pubkey id_ed25519 | pbcopy   # one key, e.g. to paste into GitHub
passman ssh pubkey --write               # restore ~/.ssh/<name>.pub files
passman --vault work ssh pubkey --write
```

`--write` saves each key as `~/.ssh/<file>.pub` (or in `--dir`), where `<file>`
is the entry name without `ssh/` (other characters than letters, digits, `.`,
`_` and `-` become `-`): `ssh/id_ed25519` → `id_ed25519.pub`,
`ssh/aws.pem` → `aws.pem.pub`. That is the file ssh reads next to
`IdentityFile ~/.ssh/<file>`. Use it on a new machine whose vault arrived
through git sync, or after deleting the `.pub` files. Existing files are never
overwritten; a file holding a different key is reported.

---

### ssh env

Print the exports that route ssh through passman and (re)write the small
`SSH_ASKPASS` helper at `~/.passman/askpass`:

```bash
eval "$(passman ssh env)"     # add this line to ~/.zshrc or ~/.bashrc
```

Output:

```bash
export SSH_AUTH_SOCK='/Users/you/.passman/ssh-agent.sock'
export SSH_ASKPASS='/Users/you/.passman/askpass'
export SSH_ASKPASS_REQUIRE='force'
```

`force` is required because ssh only consults `SSH_ASKPASS` when `DISPLAY` is
set otherwise, which terminals on macOS never do.

`ssh env` also starts the agent when it is not running (after a reboot or
logout), so `SSH_AUTH_SOCK` always points at a live socket. While a vault is
locked, the agent still lists its keys, and offers to unlock that vault when
ssh asks for a signature (see [SSH agent](#ssh-agent)). With
`force`, every ssh
prompt (passphrases, host key confirmations, passwords) goes through
`passman ssh askpass`, which answers on your terminal when there is one and
through a dialog when there is not.

---

### ssh askpass

The `SSH_ASKPASS` implementation; ssh runs it, never you. It receives the prompt
as its only argument and prints the answer:

- `Enter passphrase for key '<file>'` prompts are answered from the vault entry
  `ssh/passphrase/<file name>` when it exists (for example
  `ssh/passphrase/id_ed25519`). Unlocking the vault may ask for the master
  password first. Retry prompts (`Bad passphrase, try again`) always ask you,
  so a stale vault value cannot loop.
- Other secret prompts ask you (terminal or dialog).
- `SSH_ASKPASS_PROMPT=none` prompts (host key confirmations) show a visible
  input.
- `SSH_ASKPASS_PROMPT=confirm` prompts show a Deny/Allow dialog and exit `0`
  for Allow, `1` for Deny.

---

### unlock

Ask for the master password, verify it, and cache it in the background agent
for the vault's `session-timeout`. Commands that follow (including ones run by
scripts) do not prompt until the session expires or `passman lock` runs.
Running it on an unlocked vault refreshes the session.

```bash
passman unlock
passman --vault work unlock && ./deploy.sh
```

- Exits non-zero when the password is wrong, the vault does not exist, or the
  password cannot be cached (agent unreachable, or `session-timeout` is `0` —
  checked before prompting). A script chained with `&&` only runs once the
  vault is really unlocked.
- Status goes to stderr; nothing is written to stdout.
- A vault without a password succeeds immediately ("nothing to unlock").
- Also loads the vault's SSH keys into the agent, like any other unlock, and
  restarts their `ssh-timeout` (keys that already expired are loaded again).

---

### lock

Immediately clear all cached master passwords and loaded SSH keys from the
background agent. The next vault operation will prompt for the password again.
ssh still sees every vault's keys, and the first signature asks to unlock the
vault that holds the key.

```bash
passman lock
```

---

### upgrade

Upgrade passman to the latest GitHub release. It downloads the prebuilt binary for this platform, checks it against signed checksums, and replaces the current binary.

```bash
passman upgrade
```

Needs no `git` or `go`, only network access to GitHub.

1. Reads the latest release from the GitHub API (`/repos/rogeriotaques/passman/releases/latest`; drafts and pre-releases are skipped).
2. Compares the tag with the installed version using semver precedence. It only installs a **newer** version. If the installed version is equal it prints `Passman is up to date.`; if it is newer (for example a local build ahead of the last release) it prints `Passman <installed> is newer than the latest release (<latest>).` and changes nothing.
3. Downloads `checksums.txt` and `checksums.txt.sig` and verifies the Ed25519 signature with the public key built into passman. A bad or missing signature stops the upgrade.
4. Downloads `passman_<version>_<os>_<arch>` into a temp file next to the current binary, checks its SHA-256 against the signed checksums, then atomically renames it over the current binary (symlinks are followed, so the link target is replaced). On any failure the current binary is left untouched.
5. If the background agent is running, restarts it from the new binary (step `Restarting the passman agent`). The agent outlives the command that started it, so otherwise it would keep serving SSH with the old code. Cached passwords are dropped; the next command asks for the master password once.

The version is part of every asset name, so the signed checksums of an older release cannot be passed off as a newer one. Builds that are not a release version (`dev`) refuse to upgrade. Supported platforms: darwin and linux, amd64 and arm64.

Output shows one step at a time with a spinner that turns into `✓` when the step completes: checking for new versions, updating (from the current version to the latest), then `Done.`. Without a terminal (piped output) it prints plain completed lines; set `NO_COLOR` to keep the spinner without colors.

#### Releasing

1. Bump `VERSION` (strict semver, `MAJOR.MINOR.PATCH` with optional pre-release/build) and commit.
2. Create the GitHub release for the matching tag: `gh release create v<VERSION> --notes "..."`.
3. The `Release` workflow (`.github/workflows/release.yml`) checks that the tag matches `VERSION`, runs the tests, builds the four binaries, writes `checksums.txt`, signs it with the `RELEASE_SIGNING_KEY` secret, verifies the signature against the committed public key, and uploads everything to the release. Until it finishes (about 1–2 minutes), `upgrade` reports that the release is still building.

The signing key is an Ed25519 seed. To rotate it, run `go run ./tools/release keygen <seed-file>`, put the printed public key in `internal/release/release.go`, update the secret (`gh secret set RELEASE_SIGNING_KEY < <seed-file>`), and ship a release signed with the **old** key first, so existing installs can still verify it.

An invalid or empty `VERSION` makes the binary exit with an error.

---

## Session caching

Passman caches the master password in a background agent (similar to
`ssh-agent`) so you don't have to re-enter it for every command.

- The agent communicates over a Unix domain socket (`~/.passman/agent.sock`)
- The socket is created with `0600` permissions (owner-only access)
- Passwords are held in memory with a configurable TTL
- The agent auto-starts on first use and auto-shuts down when all entries expire
  (unless it serves SSH, see below)
- The agent reports its version. Every command that unlocks a vault (and
  `passman ssh env`) checks it and replaces an agent left running by an
  **older** passman (or one too old to report a version) with the current
  binary. A newer agent or a `dev` build is left alone, so two installed
  binaries never keep restarting each other

## SSH agent

The same background agent serves the SSH agent protocol on
`~/.passman/ssh-agent.sock`. Point `SSH_AUTH_SOCK` at it with
`eval "$(passman ssh env)"`.

- Whenever a vault is unlocked (any command that reads it), the agent loads the
  vault's private keys and serves them for `ssh-timeout` minutes (default 8
  hours); each unlock restarts that count. `passman lock` drops them
  immediately.
- Each load also writes the keys' public halves to `ssh-keys.pub` next to the
  vault (authorized_keys format, `0600`, kept out of git sync). This list is
  for the agent only; ssh never reads it.
- **Every vault**: while a vault under `~/.passman/vaults/` is locked, the
  agent still lists its keys from that list. ssh therefore never falls back
  to reading an `IdentityFile` `.pub` as a private key (the misleading
  "UNPROTECTED PRIVATE KEY FILE" error), and `ssh-add -l` works without a
  prompt. A key that sits in several vaults is listed once.
- When ssh asks for a signature with a key of a locked vault, the agent shows
  a password dialog naming the vault, the key and the requesting process,
  e.g. `The passman vault "work" is locked`. Only that vault is unlocked, and
  ssh only asks for a signature with a key the server accepts, so connecting
  to GitHub never asks for your work vault. Typing the master password counts
  as the approval (no separate Deny/Allow dialog, and the grace period below
  starts). If you cancel, ssh reports `agent refused operation`.
- That unlock loads SSH keys only: the master password is not cached for
  other commands, so a program connecting to the socket cannot widen its
  access by triggering the prompt. Prompts are rate-limited per vault: 10
  seconds, doubling after each cancelled prompt (up to 15 minutes), reset by a
  successful unlock; inside that window signatures are refused without a
  dialog. Only one dialog is shown at a time. `passman unlock` (with
  `--vault`) always works. Turn the prompt off for a vault with
  `passman --vault <name> vault config ssh-unlock-prompt off` to unlock it
  only explicitly.
- Before a vault's list exists (keys added with an older version and no
  unlock since), the agent offers to unlock the default vault when ssh lists
  keys instead.
- Private keys never leave the agent. ssh only receives signatures, and with
  `ssh-confirm on` (the default) a signature pops a Deny/Allow dialog naming
  the requesting process and the key. One approval covers the same program
  (same executable path, e.g. `/usr/bin/ssh`) and key for `ssh-confirm-grace`
  seconds, so a `git pull && git push` asks once, not three times. Every use
  restarts that window, up to `ssh-confirm-max` minutes after the approval,
  so steady work is not interrupted while an idle approval still lapses
  quickly. A denial revokes the approval; `passman lock` clears them all.
- `ssh-add` cannot add, remove, or lock keys in this agent: the vault is the
  only way in or out.
- A vault with `ssh-timeout 0` never contributes keys, and its public key
  list is removed.

### Public key files for ssh

ssh needs a public key file per key to choose which agent key to offer to a
host (`IdentityFile`, and required with `IdentitiesOnly yes`). Passman leaves
those files where ssh users already keep them, in `~/.ssh`, so existing
configs keep working:

| `~/.ssh/config` | Works with passman |
| --------------- | ------------------ |
| `IdentityFile ~/.ssh/id_ed25519` | Yes: ssh reads `~/.ssh/id_ed25519.pub` next to it to find the key in the agent |
| `IdentityFile ~/.ssh/id_ed25519.pub` | Yes |
| no `IdentityFile`, no `IdentitiesOnly` | Yes: ssh offers every key the agent lists |

Moving a key to passman:

```bash
passman ssh add ~/.ssh/id_ed25519      # creates ~/.ssh/id_ed25519.pub if missing
ssh -T git@github.com                  # check it works through the agent
rm ~/.ssh/id_ed25519                   # after a backup; keep the .pub file
```

On another machine (vault synced with git), restore the `.pub` files with
`passman ssh pubkey --write` (once per vault with `--vault`).

If the agent is unreachable (`SSH_AUTH_SOCK` unset or pointing elsewhere), ssh
looks for the private key file instead: `IdentityFile ~/.ssh/id_ed25519` then
reports `no such identity`, and `IdentityFile ~/.ssh/id_ed25519.pub` reports
"UNPROTECTED PRIVATE KEY FILE" (or `invalid format` with `0600`). Run
`eval "$(passman ssh env)"` in that shell.

## Security

- **Encryption**: AES-256-GCM with Argon2id key derivation
- **Atomic writes**: vault is written to a temp file then renamed, preventing
  corruption
- **File locking**: advisory flock prevents concurrent writes
- **Memory zeroing**: passwords, keys, and plaintext are zeroed after use
- **Clipboard clearing**: passwords auto-clear from clipboard after 30 seconds
- **Agent security**: Unix sockets with 0600 permissions, passwords zeroed on
  expiry and lock; SSH keys are served as signatures only, each one
  approved by you by default
