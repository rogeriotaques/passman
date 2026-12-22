# Work Log

## 2026-12-22: Replace an outdated agent automatically (0.9.1)

- **Report**: while locked, `git pull --rebase` showed the GUI master password dialog; after typing the password ssh still failed with the old "key not given to ssh" error. `passman lock && passman unlock` first made it work.
- **Root cause**: the running `passman _agent` (pid 84785) had been started on **Dec 15 12:07**, before 0.9.0, and was never restarted after `upgrade`. It still had Bug 2 from 0.9.0 (expired keys never reloaded because `ssh.loaded` survived `Expire`): the dialog accepted the password and loaded nothing, so ssh fell back to the `.pub` IdentityFile. `lock` clears `ssh.loaded`, which is why the workaround worked. It also never wrote `ssh-keys.pub` (none existed in the vault dir). The 0.9.0 code already handles this case; the new tests `TestServer_SSHOnDemandUnlockAfterKeysExpired` and `TestServer_SignWhileLockedAfterKeysExpired` fail with the Extend check removed, so they pin the fix.
- **Fix** (agents outlive upgrades, so make them replaceable): ping replies carry `Response.Version` (`Server.Version`, set in `cmd/agent.go`). `agent.EnsureAgent(sock, sshSock, vault, outdated)` stops an agent that `outdated` flags (`Client.Shutdown`: SIGTERM to the pid from the socket's peer credentials, so it also works for old agents with no version, then waits up to 5 s for the socket to go quiet) and spawns a new one. `cmd.agentOutdated`: empty version or an older semver → replace; newer, equal or `dev` on either side → keep (two installed binaries do not keep restarting each other). `storeInAgent` now calls `ensureAgent` **before** the store (not only after a failed one), so any vault command, `unlock`, and `ssh env` replace a stale agent. `upgrade` restarts a running agent from the new binary (`restartAgent`, step "Restarting the passman agent"; failure is an error that says the binary was upgraded).
- **Refactor**: `sshagent.PeerPID(conn)` exported (platform files split into `PeerPID` + `processName`, shared `peerProcess` in `peer.go`). Gotcha: on macOS `LOCAL_PEERPID` fails once the peer has closed, so the client reads it right after dialing. `agent.spawnAgent` and `agent.stopProcess` are seams (the real `stopProcess` refuses to signal its own process).
- **CLI prompt instead of GUI**: not done. The agent is a daemon detached with `Setsid`; ssh asks it for a signature with no terminal attached (git pipes ssh's stdin). Prompting on the caller's tty would mean the agent opening another process's terminal. Kept the GUI dialog and made it work.
- **Tests**: `internal/agent/client_test.go` (`TestServer_PingReportsVersion`, `TestClient_ShutdownStopsTheAgent`, `..._ShutdownWithoutAgentIsANoop`, `TestEnsureAgent_KeepsAgentThatIsNotOutdated`, `..._ReplacesOutdatedAgent`, `..._StartsAgentWhenNoneRuns`), the two expiry regressions above, `TestAgentOutdated`, `TestStoreInAgent_ChecksRunningAgent`, `TestUpgrade_RestartsRunningAgent`, `..._NoAgentRunningNothingToRestart`, `..._AgentRestartFailureIsReported`. Suite clean under `-race`.
- **E2E** (isolated `HOME` under `/tmp`, because the opencode temp path exceeds the 104-byte socket limit): a 0.9.0 binary started the agent → `passman-new unlock` replaced it (old pid gone, new `_agent` running, password cached in the new one); later commands from either binary kept the new agent.
- **For the user's machine**: the running agent is still the pre-0.9.0 one. Once this build is installed, the first vault command (or a new shell running `passman ssh env`) replaces it. Until then: `pkill -f 'passman _agent'`, then run `passman unlock`.
- **Released**: commit `beb756a` pushed to `master`, `gh release create v0.9.1`; the Release workflow succeeded (4 binaries + signed checksums; signature, darwin_arm64 checksum and `--version` verified locally). The installed `~/.local/bin/passman` (0.9.0) was left for the user to run `passman upgrade`. 0.9.0's upgrade code does not restart the agent, so for this one upgrade the replacement happens on the next vault command.

## 2026-12-17: SSH keys listed while locked, unlock on first signature, every vault (0.9.0)

- **Bug 1 (misleading ssh error)**: with `IdentityFile ~/.ssh/id_ed25519.pub` + `IdentitiesOnly yes` (the user's setup), an agent with no keys (expired, locked, or the unlock dialog cancelled / in cooldown) made ssh fall back to loading the `.pub` as a private key: "UNPROTECTED PRIVATE KEY FILE ... bad permissions". Verified against a local `sshd` that when the agent *lists* the key but refuses to sign, ssh prints `sign_and_send_pubkey: ... agent refused operation` and never touches the file.
- **Fix**: after every load the agent writes `ssh-keys.pub` next to the vault (`sshagent.WritePublicKeys`: authorized_keys format, comment = entry name, 0600, atomic, only rewritten on change, removed when the vault has no keys or `ssh-timeout 0`). `SSHConfig.VaultsDir` (derived in `cmd/agent.go` from `--ssh-vault` = `<vaults dir>/default/vault.enc`) lets `Server.lockedKeys` list the keys of **every** vault that is not loaded (`LockedKey.Source` = vault path). A sign for a locked key → `Keyring.UnlockForSign(src, req)` → `Server.unlockForSign` → password dialog naming the vault, key and peer; only that vault is unlocked. A typed password counts as the approval (`Keyring.grant`, starts the grace for that peer); cancel/cooldown/`ssh-unlock-prompt off` → `ErrDenied`. `promptUnlock(vaultPath, msg)` is serialized by `sshState.unlockMu` (one dialog at a time), rate-limited **per vault** (`sshState.backoff` map, replaces `lastUnlockPrompt`/`unlockFailures`), skips missing vault files (no more stray dialog when the vault does not exist), returns early when the vault got loaded meanwhile (that request then gets the normal Allow dialog). The old `OnEmpty` path (default vault) only runs when nothing is loaded *and* nothing is listed. Side effect: `ssh-add -l` no longer prompts while locked.
- **Bug 2 (`passman unlock` did not help after expiry)**: `loadSSHKeys` skipped reloading when the vault file and password were unchanged, but `Keyring.Expire` never cleared `ssh.loaded`, so once `ssh-timeout` passed, every unlock was a no-op and ssh kept hitting the unlock dialog. Now the skip also requires `Keyring.Extend` to succeed (source still loaded), which also renews the key TTL on each unlock/Store (consistent with the sliding session TTL). Workaround for an old running agent: `passman lock && passman unlock`.
- **ssh's public key files stay in `~/.ssh`** (user's call: least disruptive for adoption; existing configs keep working). `ssh add` makes sure `<key file>.pub` exists (`ensurePublicKeyFile`: creates 0644 with comment = entry name, never overwrites, warns on a different key with the fix command) and tells the user to keep it and delete only the private key. New `ssh pubkey [name] [--write] [--dir]` prints public keys or restores `~/.ssh/<entry without ssh/>.pub` (e.g. new machine after git sync); `ssh/` prefix optional; never overwrites.
- **Rejected designs** (kept in git history on this branch): (1) one combined public key file as `IdentityFile` — ssh reads only the **first** key of an `IdentityFile` (verified); (2) per-key files in `~/.passman/ssh/` for the default vault only (commit `655cafe`, reverted) — required editing `~/.ssh/config` and did not cover keys in other vaults.
- **Git**: `ignoreRules` gained `ssh-keys.pub`; `ensureIgnoreRules` appends missing rules on `Init` and every `Sync`, so existing backup repos do not commit the list.
- **ssh behaviours verified** (throwaway agent + local sshd): `IdentityFile foo` without `.pub` makes ssh read `foo.pub` for the public half (`no such identity` INFO line when the agent lacks it); agent lists key + refuses → `agent refused operation`, no file fallback; no agent + `IdentityFile x.pub` (0600) → `Load key ...: invalid format`. ssh expands `~` from the passwd entry, not `$HOME`, so isolated-HOME e2e tests need `-F` and absolute paths.
- **Tests**: keyring (`TestKeyring_ListsLockedKeysWithoutOnEmpty`, `..._LockedKeyNotListedTwiceWhenLoaded`, `..._SignLockedKeyUnlocksAndCountsAsApproval`, `..._SignLockedKeyCancelled`, `..._SignLockedKeyUnlockedByAnotherRequestStillConfirms`, `..._SignUnknownKeyDoesNotUnlock`, `..._Extend`), `pubcache_test.go`, agent (`TestServer_StoreReloadsKeysAfterTheyExpired` — failed before the fix, `..._StoreWritesPublicKeyCache`, `..._ListsCachedKeysWhileLockedWithoutPrompting`, `..._SignWhileLockedUnlocksOnce`, `..._SignWhileLockedCancelled`, `..._ConcurrentSignsWhileLockedShareOnePrompt`, `..._SSHTimeoutZeroRemovesPublicKeyCache`, `..._StoreRenewsSSHKeyTTL`, multi-vault: `..._ListsLockedKeysOfEveryVault`, `..._SignUnlocksOnlyTheVaultHoldingTheKey`, `..._UnlockCooldownIsPerVault`, `..._UnlockPromptOffForOneVault`, `..._SSHTimeoutZeroVaultIsNotListed`, `..._NoUnlockDialogForMissingVault`; helper `writeVaultIn` for the `<dir>/<name>/vault.enc` layout), cmd (`TestSSHAdd_CreatesMissingPublicKeyFile`, `..._KeepsExistingPublicKeyFile`, `..._WarnsWhenPublicKeyFileHoldsAnotherKey`, `TestSSHPubkey_*`, `TestPublicKeyFileName`), sync (`TestSync_AddsMissingIgnoreRulesToOlderRepos`). Suite clean under `-race`.
- **E2E** (isolated `HOME`, local `sshd` on 127.0.0.1:22998, `ssh-confirm off` + `ssh-unlock-prompt off` so no dialogs, two vaults `default` + `work`, private keys deleted, `.pub` kept): `ssh-add -l` lists both keys while locked; both hosts → `agent refused operation`; `passman --vault work unlock` → work host OK, personal host still refused; `ssh add` created the missing `aws.pem.pub`; `ssh pubkey --write --dir` restored it. Gotcha: set the config before anything connects, or a real `osascript` dialog pops up on the user's screen (happened once).
- **Release**: shipped together with the signed-release `upgrade` in 0.9.0. Rebased onto `6f61e3c`, fast-forwarded `master`, pushed, `gh release create v0.9.0`; the Release workflow succeeded (4 binaries + signed checksums; signature and darwin_arm64 checksum verified locally). The first push failed with the original "UNPROTECTED PRIVATE KEY FILE" error: the running agent was still the old code with expired keys; `passman lock && passman unlock` fixed it. Work done in worktree `ssh-locked-list` (branch `ssh-locked-list`). After installing, restart the running `passman _agent`; the user's `~/.ssh/config` needs no change.
- **Ideas**: close an already-open unlock dialog when the keys get loaded another way (`passman unlock` in a terminal; needs cancellation in `prompt.Prompter`); with `ssh-confirm on`, an explicit terminal unlock does not pre-approve signatures (user only cared about the password dialog).

## 2026-12-17: `passman upgrade` from signed GitHub releases (0.9.0)

- **Why**: `upgrade` cloned `master` twice and built it with no integrity check (anything pushed to `master` was installed). It also used `!=` instead of semver precedence, so a lower `VERSION` on `master` downgraded. It also required `git` and `go`.
- **Change** (`cmd/upgrade.go`): reads `releases/latest` from the GitHub API and compares the tag with `compareVersions` (`cmd/version.go`, full semver precedence, digit strings compared without parsing). Equal → `Passman is up to date.`; installed newer → `Passman X is newer than the latest release (Y).` with no downloads. To upgrade it downloads `checksums.txt` + `checksums.txt.sig`, verifies the Ed25519 signature with `release.PublicKey`, then streams `passman_<ver>_<os>_<arch>` into a temp file next to the destination while hashing it. The binary is installed (chmod 0755 + atomic rename, symlinks resolved) only if the SHA-256 matches. Size caps on every download. `dev` builds refuse. If the assets aren't uploaded yet it reports "may still be building, try again". The `git`/`go` prerequisites, cross-device copy and source build are gone.
- **New**: `internal/release` (`PublicKey`, `AssetName`, `GenerateKey`, `Sign`, `Verify`, `ParseChecksums`), `tools/release` (`keygen <seed-file>` / `sign` / `verify`), `.github/workflows/release.yml` (on `release: published`: tag == `v$VERSION`, `go test`, 4 static builds, `sha256sum`, sign + verify against the committed key, `gh release upload --clobber`; actions pinned by SHA).
- **Key**: generated 2026-12-17. Public `Y8IuHtT7tB6eHzyWbB3Mftw+I5Edvn/R/MXeX8l671c=`. Seed set as repo secret `RELEASE_SIGNING_KEY` and kept at `~/.passman/release-key/release-signing-key` (0600) for the user to move into the vault. It was never printed.
- **Version in asset names**: this binds the signed checksums to one release, so an older signed release relabelled as a newer tag fails (`TestUpgrade_RejectsReplayedOlderRelease`).
- **Tests** (`cmd/upgrade_test.go`, `internal/release/release_test.go`): `httptest` fake release server: up to date, never downgrades, success, checksum mismatch, tampered checksums, other key, replay, assets missing, no platform build, bad tag, API error, dev build, size cap, `TestCompareVersions`. The test suite also passes on Linux (`golang:1.25` container, no global git identity).
- **Transition**: v0.8.x binaries still use the old clone-and-build upgrade, so they reach 0.9.0 that way once. From 0.9.0 on, upgrades use the signed binaries.

## 2026-12-16: `secret list --all` bypasses the selector (0.8.2)

- **Bug**: in a terminal, `passman secret list --all` / `-a` still opened the interactive selector (15-row window), so the full list was never printed. `--all` only affected the plain (piped) output path.
- **Fix** (`cmd/list.go`): the selector is used only when `app.Interactive && !showAll`; `--all` always prints every name as plain text.
- **Tests**: `TestList_AllFlag_BypassesSelector` (`--all` and `-a`, with `Interactive` on and an `*os.File` stdin so the old code reached the selector and printed nothing).
- **Docs**: `docs/DOCS.md` and `README.md` describe `--all` as plain, untruncated output.
- **Released**: tagged and released `v0.8.2`.

## 2026-12-16: `passman upgrade` progress UI

- **Why**: `upgrade` mixed `•` status lines with git clone/build output; the user wanted smooth step output with an animated spinner that completes.
- **Change** (`cmd/spinner.go`, `cmd/upgrade.go`): `progress` renders steps with a braille spinner (`⠋⠙…`) in cyan that turns into a green `✓` (or red `✗` on failure); a dim `│` separates steps. Flow: `Checking for new versions...` → `Passman is up to date.` or `Updating from <old> to <new>` → `Done.` Prerequisites (`git`, `go`) checked before any output. On a terminal colors are enabled unless `NO_COLOR` is set (spinner disabled for `TERM=dumb`); without a terminal it prints plain `✓`/`│` lines with no ANSI. `git`/`go` output is captured with `CombinedOutput` and included in the error only on failure.
- **Tests** (`cmd/upgrade_test.go`): updated upgrade expectations (new copy, no ANSI/spinner when not interactive, no output on missing git) and added `TestProgress_*` (spinner animation + completion, plain glyph layout, fail clears spinner once).
- **Docs**: `docs/DOCS.md` upgrade section, `docs/knowledge/commands.md` DRY helpers.
- **Released**: commit `b01b304` pushed to `master`, tagged and released `v0.8.0`; installed binary left for the user to upgrade manually with `passman upgrade`.
- **0.8.1 follow-up**: output wrapped in empty lines (`progress.next` prints a blank line before the first step; `progress.end` prints one after the last line), tests updated. Released: commit `eac06c7` pushed to `master`, tagged and released `v0.8.1`.

## 2026-12-15: `passman unlock` (0.7.0)

- **Why**: scripts needed the vault unlocked first; the workaround `passman secret list` opened the interactive selector, which had to be dismissed with Ctrl+C.
- **Change** (`cmd/unlock.go`): root command `unlock` (`--vault` aware, no args). It prompts (or reads a stdin line), decrypts the vault to verify the password, and caches it in the agent for `session-timeout`. It **fails** when the password cannot be cached (no socket, `session-timeout 0` — checked before prompting, agent unreachable/fails to start) so `unlock && script` never goes on to a script that will prompt anyway. Passwordless vaults succeed with "nothing to unlock". Status goes to stderr, stdout stays empty. If the vault is already unlocked, the session TTL is refreshed.
- **Refactor** (`cmd/input.go`): `cacheInAgent` is now a best-effort wrapper around the new `storeInAgent(pw) error`; `errAgentNotConfigured`, `errSessionCacheOff`.
- **Tests**: `cmd/unlock_test.go` (caches + no stdout, wrong password not cached, agent unavailable, auto-start, session-timeout 0 without prompt, passwordless, missing vault, `--vault` name, extra args).
- **Released**: commit `7f8ce42` pushed to `master`, tagged and released `v0.7.0`. The installed `~/.local/bin/passman` was left at 0.6.0 on purpose and upgraded with `passman upgrade` (0.6.0 → 0.7.0 worked; a second run reports "Already up to date").

## 2026-12-15: `secret export` no longer prints secrets by default (0.6.0)

- **Bug**: `secret export` uses `DisableFlagParsing`, and `parseExportArgs` silently skipped `--help`/`-h` and every unknown flag, so `passman secret export --help` (or `-h`, or a typo like `--hlep`) unlocked the vault and printed every secret. A bare `secret export` also dumped all values to stdout — easy to leak into scrollback, logs, or an agent transcript. Also, `--vault <name>` made `<name>` the secret filter (`export --vault work` exported nothing).
- **Fix** (`cmd/export.go`): args parsed into `exportOptions`; `-h/--help` shows usage before touching the vault; unknown flags / extra positional args error. Exactly one destination required: `-o/--output <file>` (atomic temp+rename, 0600, refuses existing file unless `-f/--force`, prints only a count), `--eval -- <cmd>` (unchanged), or `-p/--print` (explicit opt-in, mirrors `get --print`; with `--eval` emits `export` lines). `--eval` alone now errors (use `--eval --print`). Removed `shellQuoteKV`/`argsAfterDash`.
- **Breaking**: `passman secret export > .env` → `passman secret export -o .env` (or add `--print`); `eval "$(passman secret export --eval)"` → add `--print`.
- **Tests**: `TestExport_NeverPrintsValuesWithoutOptIn` (help, -h, typo, bare, --eval, --vault), `TestExport_HelpShowsUsage`, `TestExport_NoDestination_Errors`, `TestExport_UnknownFlag_Errors`, `TestExport_ConflictingDestinations_Error`, `TestExport_Output_*`, `TestExport_VaultFlagValueIsNotAFilter`; existing export tests now pass `--print`.
- **Deployed**: installed to `~/.local/bin/passman` (the binary on `PATH`; `/usr/local/bin/passman` no longer exists), tagged and released `v0.6.0`. `~/.zshrc` only runs `passman ssh env`, which is unaffected.

## 2026-12-15: Sliding SSH approval grace (0.5.0)

- **Why**: the user still saw too many Allow dialogs; the 60 s grace counted from the click, so steady work kept re-prompting.
- **Change**: approvals store `{granted, lastUsed}`. With `LoadOptions.ConfirmMax > 0` an approval is valid while `now-lastUsed < grace` **and** `now-granted < max`; each covered use refreshes `lastUsed`. `ConfirmMax 0` keeps the old fixed window. New config `ssh-confirm-max` (minutes, default 60) wired through `Server.Store`.
- **Tests**: `TestKeyring_ConfirmGraceSlidesWithUse`, `TestKeyring_ConfirmMaxCapsSlidingGrace`, `TestKeyring_ConfirmMaxZeroKeepsFixedWindow`, `TestConfig_SSHConfirmMax`; `ageApprovals` test helper replaces the inline map rewrites.
- **Also**: the user's `~/.ssh` keys (`id_ed25519`, `wovn-west.pem`, `rogerio-wovn.pem`) were moved into the vault; `~/.ssh/config` dropped `UseKeychain`/`AddKeysToAgent` (the latter made ssh try `Add` on this agent, which shows up as a refused operation).

## 2026-11-18: SSH agent + SSH_ASKPASS (0.4.0)

- **Why**: a security review found three unencrypted SSH private keys in `~/.ssh` (GitHub + bastions, two AWS `.pem`). Instead of 1Password's SSH agent, passman now plays that role: keys live in the vault, ssh gets signatures only.
- **New packages**:
  - `internal/sshagent`: `Keyring` implements `agent.ExtendedAgent` (x/crypto). Keys grouped by source vault with TTL; `Sign`/`SignWithFlags` (rsa-sha2-256/512) gated by a `Confirmer`; `Add`/`Remove`/`Lock` rejected (`ErrUnsupported`); `ServeConn` resolves the peer pid/name (`peer_darwin.go` LOCAL_PEERPID, `peer_linux.go` SO_PEERCRED) for the confirmation text; `OnEmpty` hook for on-demand unlock; exported `ParseKey`.
  - `internal/prompt`: `Prompter` (Confirm/Secret/Text) + `Mock`. macOS uses `/usr/bin/osascript` with the message passed as an **argument** (`on run argv`), not interpolated — verified `system attribute` mangles UTF-8 and string interpolation would be injectable. Other OSes delegate to `ssh-askpass`.
- **Agent** (`internal/agent/server.go`): `EnableSSH(SSHConfig)` adds a second listener. `Store` synchronously loads the vault's keys (skipped when file mtime/size and password are unchanged — stat + constant-time compare), reading `ssh-timeout`/`ssh-confirm` from the vault's `config.json`. `Lock`/expiry/`Stop` clear keys. On-demand unlock (`UnlockVault` + `PromptPassword`) loads keys **without** caching the master password; cooldown 10 s doubling per cancelled prompt up to 15 min (`unlockFailures`), reset on success; `ssh-unlock-prompt off` disables it. `idle()` keeps the agent alive when on-demand unlock is configured. `EnsureAgent(sock, sshSock, sshVault)` passes `--ssh-socket/--ssh-vault`, now `Setsid` so closing the terminal does not kill the agent; `_agent` stops on SIGINT/SIGTERM/SIGHUP.
- **Config**: `ssh-timeout` (minutes, default 480, 0 disables), `ssh-confirm` (on/off, default on), `ssh-unlock-prompt` (on/off, default on); `SSHKeyTTL()`, `SSHConfirmEnabled()`; shared `onOff`/`parseOnOff`/`parseMinutes` helpers.
- **Commands** (`cmd/ssh*.go`): `ssh add <file> [--name]` (64 KiB limit, decrypts with prompted passphrase, re-marshals unencrypted via `ssh.MarshalPrivateKey`, prints fingerprint + public key), `ssh list`, `ssh env` (exports + writes `~/.passman/askpass` wrapper, 0700, atomic; `SSH_ASKPASS_REQUIRE=force` because ssh ignores askpass without `DISPLAY`), `ssh askpass` (confirm/none/secret modes; vault lookup `ssh/passphrase/<file>` for OpenSSH prompt wordings incl. ssh-keygen's `"..."` and ssh-add's `(will confirm each use)`; never answers "Bad passphrase" retries from the vault; `attachTTY()` reopens `app.TTYPath` when stdin is redirected).
- **App**: `SSHSocketPath`, `SSHUnlockVault` (always the default vault), `AskpassPath`, `Prompter`, `GUIPassword`, `TTYPath`. `readPassword`: terminal → dialog (when `GUIPassword`) → stdin line. `saveAndSync` re-stores the password so a running agent reloads keys right after `ssh add`/`remove`.
- **Tests**: `internal/sshagent/keyring_test.go`, `internal/agent/ssh_test.go`, `internal/prompt/prompt_test.go` (fake osascript), `cmd/ssh_test.go`, config tests. Lesson: `app.GUIPassword` leaked between tests and silently created passwordless vaults — `setupTestApp` now resets it and sets `TTYPath` to `/dev/null`.
- **Verified manually** (isolated `HOME`): `ssh-add -l` lists vault keys; `ssh-keygen -Y sign` through the agent for ed25519 and RSA (`rsa-sha2-512`); `ssh-add -D` refused; `ssh-keygen -y` on an encrypted file key answered by `ssh askpass` from the vault.
- **Docs**: README, `docs/DOCS.md` (ssh commands, config keys, "SSH agent" section), knowledge files. `VERSION` 0.4.0.
- **Git sync hardening** (same day, while backing up the real vault): `Init` uses `git init -b main` and writes `.gitignore` (`*.lock`, `*.tmp`); `gitCmd` passes `-c commit.gpgsign=false` and `GIT_TERMINAL_PROMPT=0` (the user's global `commit.gpgsign=true` would have made background sync prompt for GPG); `Sync` skips `pull --rebase` when `ls-remote --exit-code` says the remote has no `main` yet (exit 2) so the first push to an empty repo works; `vault config git <url>` now initialises the repo for an existing vault. Tests isolate git with `GIT_CONFIG_GLOBAL`/`GIT_CONFIG_NOSYSTEM` and use bare `-b main` remotes.
- **Approval grace** (user got two dialogs for one `vault sync`): `LoadOptions.ConfirmGrace` / config `ssh-confirm-grace` (seconds, default 60). `Keyring.approved()` remembers an Allow per `approvalKey{fingerprint, peer executable path}`; unknown peers and grace 0 always prompt; Deny deletes the approval; `Unload`/`Expire`/`Clear` drop approvals of the affected keys. `Sync` now pushes optimistically and only pulls on a rejected push (one connection → one dialog); `remoteHasBranch` removed.
- **Lifecycle bugs** (found restarting the real agent): (1) `Start` returned when the control listener closed, so the process exited mid-`Stop` and left a stale `ssh-agent.sock` (ssh then gets "connection refused"); now `Stop` uses `sync.Once` and closes a `stopped` channel that `Start` and `Done()` wait on. (2) Nothing restarted the agent after a reboot until a vault was unlocked; `ssh env` now calls `ensureAgent` (warning only on failure). Tests: `TestServer_StartReturnsOnlyAfterCleanup`, `TestSSHEnv_StartsAgent`, `TestSSHEnv_AgentStartFailureIsOnlyAWarning`. Suite clean under `-race`.
- **Gotcha**: `ssh-add -l` against an agent with no keys loaded triggers the on-demand unlock dialog (that is the design: listing is how ssh discovers keys). Never use it as a passive health check.
- **Not done / ideas**: list public keys while locked (cache `.pub` data outside the vault) and unlock on the first sign instead of the first list; Touch ID instead of the Deny/Allow dialog (needs cgo + LocalAuthentication); `passman lock` on screen lock; per-key confirm setting; export the public key of a stored key (`ssh pubkey`).

## 2026-10-28: Show version in the help banner

- **Change**: split `banner` into `bannerArt` + `bannerText()` in `cmd/root.go`. The tagline now ends with `• v<version>`, e.g. `Manage secrets from your terminal • v0.3.0`.
- **Wiring**: `SetVersion` also refreshes `rootCmd.Long` — Cobra copied it at init, the same trap as `rootCmd.Version`.
- **Tests**: `TestSetVersion_UpdatesBanner`.
- **Deployed**: rebuilt and installed `/usr/local/bin/passman` (0.3.0).

## 2026-10-28: Group CLI by noun (0.3.0)

- **Change**: top-level commands grouped by noun. New tree:
  - `secret`: `add`, `get`, `list`, `remove`, `export`, `import`
  - `vault`: `init`, `list`, `passwd`, `config`, `sync`, `destroy`
  - root: `generate`, `lock`, `upgrade` (+ hidden `_agent`)
- **Renames**: `rm` → `remove`; `vaults` → `vault list`. No aliases or shims (single user).
- **Files**: new `cmd/secret.go`, `cmd/vault.go`; `cmd/rm.go` → `cmd/remove.go`; `cmd/vaults.go` → `cmd/vault_list.go`; registrations moved from `rootCmd` to the group commands.
- **Tests**: every `runCmd` call updated; new `TestVaultList`. Full suite green.
- **Docs**: `README.md`, `docs/DOCS.md` (rewritten command sections), `docs/knowledge/commands.md`.
- **Version**: bumped minor to `0.3.0`; rebuilt and installed `/usr/local/bin/passman`.

## 2026-10-28: Enforce semver on `VERSION`

- **Change**: added `cmd/version.go` with a strict semver pattern (`MAJOR.MINOR.PATCH`, optional pre-release/build, no leading zeros). `version` and `SetVersion` moved there from `root.go`.
- **Behaviour**:
  - `SetVersion` returns an error for empty/invalid values; `main.go` prints it and exits 1.
  - `fetchLatestVersion` validates the clone's `VERSION` before `upgrade` builds.
  - `TestRepoVersionFile_IsSemver` fails CI if the committed `VERSION` is malformed.
- **Tests**: `TestSetVersion_AcceptsSemver`, `TestSetVersion_RejectsInvalid`, `TestFetchLatestVersion_Invalid`, `TestRepoVersionFile_IsSemver`.
- **Deployed**: rebuilt `/usr/local/bin/passman`; reports `0.2.0`.
- **Files changed**: `cmd/version.go`, `cmd/root.go`, `cmd/upgrade.go`, `main.go`, `cmd/cmd_test.go`, `cmd/upgrade_test.go`, `docs/DOCS.md`, `docs/knowledge/tech-stack.md`

## 2026-10-28: Switch to semver (0.2.0)

- **Change**: replaced the commit-hash version with semver. `VERSION` at the repo root is the single source of truth (`0.2.0`).
- **Wiring**: `main.go` embeds `VERSION` with `//go:embed` and calls `cmd.SetVersion`, which updates both the package var and `rootCmd.Version` (Cobra copies the latter at init). `version = "dev"` remains only as a fallback for tests/tools.
- **upgrade**: `fetchLatestCommitHash` → `fetchLatestVersion`; it reads `VERSION` from the shallow clone. The build no longer injects `-ldflags -X ...version=<hash>` because the clone embeds its own `VERSION`. Output now shows semver.
- **Tests**: `TestFetchLatestVersion`, `TestFetchLatestVersion_MissingFile`, `TestSetVersion_UpdatesReportedVersion`, `TestSetVersion_EmptyKeepsCurrent`; upgrade tests now use a fake repo with `VERSION`.
- **Deployed**: rebuilt `/usr/local/bin/passman`; `passman --version` reports `0.2.0`.
- **Files changed**: `VERSION`, `main.go`, `cmd/root.go`, `cmd/upgrade.go`, `cmd/upgrade_test.go`, `cmd/cmd_test.go`, `README.md`, `docs/DOCS.md`, `docs/knowledge/tech-stack.md`

## 2026-10-28: Verify `add` on a missing vault leaves no lock

- **Report**: a failed `add` on a nonexistent vault supposedly locked the vault and blocked `init`.
- **Finding**: the source already returns `ErrVaultNotFound` before locking (`Store.Exists()` check in `Load` and in `loadVault`), so it creates no directory and no `.lock` file. The installed binary (`/usr/local/bin/passman`, commit 4c0534f, May 26) still prompts for the password and leaves `<vault>.enc.lock` plus the vault directory, but `init` still succeeded in the repro.
- **Change**: added `TestAdd_NonexistentVault_CreatesNoFiles` to pin "no directory, no lock file" after a failed add.
- **Deployed**: rebuilt `/usr/local/bin/passman` from the current tree (version `e34c0b3`), replacing the stale May 26 build.
- **Files changed**: `cmd/cmd_test.go`

## 2026-10-28: Stop tests from spawning agent processes

- **Bug**: `cmd` tests that touched a non-empty `SocketPath` reached `cacheInAgent` → `agent.EnsureAgent`, which re-executes `os.Executable()`. Under `go test` that is the test binary, and Go's flag parser stops at the first non-flag arg (`_agent`), so the child ran the **entire test suite again** — each pass spawning more children, exponentially.
- **Fix**:
  - Added `App.AutoStartAgent` (default `true` for the real app); `cacheInAgent` returns before spawning when it is false.
  - `setupTestApp` and the destroy tests set it to `false`.
  - Added `cmd/main_test.go` `TestMain`: if the test binary is invoked with `_agent`, it prints "refusing to start agent from test binary" and exits 1.
  - Added `ensureAgent` package seam so tests can assert zero spawn attempts.
- **Tests**: `TestCacheInAgent_AutoStartDisabled_DoesNotSpawn`, `TestCacheInAgent_AutoStartEnabled_SpawnsAgent`, `TestTestBinary_RefusesAgentInvocation`.
- **Files changed**: `cmd/root.go`, `cmd/input.go`, `cmd/main_test.go`, `cmd/cmd_test.go`, `docs/knowledge/tests.md`

## 2026-05-26: Add `passman upgrade` command

- **Feature**: Added `upgrade` command to auto-upgrade passman by cloning the repo, compiling, and replacing the current binary.
- **Files changed**: `cmd/root.go`, `cmd/upgrade.go`, `cmd/upgrade_test.go`, `docs/DOCS.md`, `docs/knowledge/commands.md`
- **Details**:
  - Added `version` variable (`"dev"` by default) to `cmd/root.go`, wired into `rootCmd.Version` for `--version` flag.
  - `upgrade` clones the `master` branch (shallow), reads the latest commit hash via `git rev-parse --short HEAD`, builds with `-ldflags` to bake the hash into the new binary, and atomically replaces the current executable.
  - Includes cross-device safe binary replacement fallback (copy + rename).
  - Tests cover: commit hash parsing, already-up-to-date, missing git/go errors, and end-to-end successful upgrade against a local `file://` repo.

## 2026-05-26: Fix wrong-password agent caching

- **Bug**: When user entered a wrong password, `getPassword()` cached it in the agent immediately. On the next command, the wrong password was retrieved from agent without prompting.
- **Fix**: Moved `cacheInAgent(password)` from `getPassword()` to `loadVault()` so passwords are only cached after successful decryption.
- **Files changed**: `cmd/input.go`, `cmd/root.go`, `cmd/cmd_test.go`

## 2026-05-20: Major Refactoring (POC → DOCS.md Spec)

### Completed

1. **Simplified Entry model** — `{Name, Username, Password, Notes, Tags, TotpSecret, CreatedAt, UpdatedAt}` → `{Name, Value}`
2. **Bumped vault version** — 1 → 2 (clean break, no migration)
3. **Rewrote importers** — .env parser uses Value field, CSV parser expects name,value columns
4. **Added "git" config key** — remote URL stored in config.json
5. **Fixed agent socket security** — umask(0077) before Listen eliminates TOCTOU race
6. **Built custom interactive selector** — replaced promptui with raw terminal + ANSI
7. **Rewrote all commands** to match DOCS.md spec:
   - init: accepts optional vault-name positional arg, empty password allowed
   - add: prompts only for secret value
   - get: simplified output (just value)
   - list: name-only search, custom selector, --all flag
   - export: single command with --eval, subprocess execution, exit code propagation
   - import: extension-based format detection (.csv/.env), --replace flag, 10MB limit
   - config: added "git" key, sets git remote when in a repo
   - sync: removed --auto flag (controlled via config)
   - passwd: allows empty passwords
8. **Removed dead code**:
   - cmd/env.go, cmd/exec.go, cmd/totp.go, cmd/gitremote.go
   - internal/totp/ package
   - storePasswordInAgent() wrapper
   - fileExists() in sync/config.go
   - ListByTag(), Tags, Username, Notes, TotpSecret fields
9. **Removed dependencies** — promptui, chzyer/readline
10. **Added DRY helpers** — loadVault(), saveAndSync(), copyToClipboard()
11. **Created documentation** — AGENTS.md, CLAUDE.md, docs/knowledge/*, docs/memory.md

### Post-refactor fixes

- **list**: removed auto-copy on single match — user must press ENTER in selector
- **empty password**: added `no_password` config flag so subsequent commands skip prompt
- **error output**: silenced cobra usage dump, errors print as sentence-case to stderr
- **completion**: disabled cobra's built-in `completion` command (not in spec)
- **export**: removed `export` prefix from default output (for `.env` file compat); `--eval` keeps it for shell eval; fixed `DisableFlagParsing` so `-- command` args work
- **destroy**: added `passman destroy [--vault name]` to permanently delete vaults with confirmation

### Test Results

All packages pass: cmd, agent, clipboard, crypto, generate, importer, selector, sync, vault
