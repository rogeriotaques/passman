package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rogerio/passman/internal/agent"
	psync "github.com/rogerio/passman/internal/sync"
	"golang.org/x/term"
)

var inputReader *bufio.Reader

// ensureAgent is a seam so tests can assert that no process is spawned. It
// also replaces an agent left running by an older passman.
var ensureAgent = func(sock, sshSock, sshVault string) error {
	return agent.EnsureAgent(sock, sshSock, sshVault, agentOutdated)
}

// agentOutdated reports whether a running agent of version running should be
// replaced by this binary: it predates version reporting (empty) or is an
// older release. A newer agent, or a dev build on either side, is left alone
// so two installed binaries do not keep restarting each other.
func agentOutdated(running string) bool {
	if running == "" {
		return true
	}
	if validateVersion(running) != nil || validateVersion(version) != nil {
		return false
	}
	return compareVersions(running, version) < 0
}

func getInputReader() *bufio.Reader {
	if inputReader == nil {
		inputReader = bufio.NewReader(app.In)
	}
	return inputReader
}

func resetInputReader() {
	inputReader = nil
}

func readPassword(prompt string) ([]byte, error) {
	if f, ok := app.In.(*os.File); ok && isTerminal(f) {
		fmt.Fprint(app.ErrOut, prompt)
		pw, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(app.ErrOut)
		return pw, err
	}

	if app.GUIPassword {
		return app.Prompter.Secret(strings.TrimSpace(prompt))
	}

	fmt.Fprint(app.ErrOut, prompt)
	line, err := readLineFromReader()
	if err != nil {
		return nil, err
	}
	return []byte(line), nil
}

func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

func readLineFromReader() (string, error) {
	r := getInputReader()
	line, err := r.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	line = strings.TrimSpace(line)
	if line == "" && err == io.EOF {
		return "", io.ErrUnexpectedEOF
	}
	return line, nil
}

func readInput(prompt string) (string, error) {
	fmt.Fprint(app.ErrOut, prompt)
	return readLineFromReader()
}

func getPassword() ([]byte, error) {
	if isNoPassword() {
		return []byte(""), nil
	}

	if app.SocketPath != "" {
		client := agent.NewClient(app.SocketPath)
		if pw, err := client.Retrieve(app.VaultPath); err == nil {
			return pw, nil
		}
	}

	pw, err := readPassword("Master password: ")
	if err != nil {
		return nil, err
	}

	return pw, nil
}

func isNoPassword() bool {
	vaultDir := filepath.Dir(app.VaultPath)
	cfg, err := psync.LoadConfig(vaultDir)
	if err != nil {
		return false
	}
	return cfg.NoPassword
}

var (
	errAgentNotConfigured = errors.New("agent not configured")
	errSessionCacheOff    = errors.New("session caching is disabled for this vault (session-timeout is 0)")
)

// cacheInAgent is best effort: commands keep working without the agent.
func cacheInAgent(pw []byte) {
	if len(pw) == 0 {
		return
	}
	_ = storeInAgent(pw)
}

// storeInAgent caches the password in the agent, starting it if allowed, and
// reports why the password could not be cached.
func storeInAgent(pw []byte) error {
	if app.SocketPath == "" {
		return errAgentNotConfigured
	}
	ttl := loadSessionTimeout()
	if ttl <= 0 {
		return errSessionCacheOff
	}
	// Starting with ensureAgent (rather than only after a failed Store) also
	// replaces an outdated agent, so `passman unlock` fixes a stale one.
	if app.AutoStartAgent {
		if err := ensureAgent(app.SocketPath, app.SSHSocketPath, app.SSHUnlockVault); err != nil {
			return fmt.Errorf("start agent: %w", err)
		}
	}
	return agent.NewClient(app.SocketPath).Store(app.VaultPath, pw, ttl)
}

func loadSessionTimeout() time.Duration {
	vaultDir := filepath.Dir(app.VaultPath)
	cfg, err := psync.LoadConfig(vaultDir)
	if err != nil {
		return agent.DefaultTTL
	}
	val, err := cfg.Get("session-timeout")
	if err != nil {
		return agent.DefaultTTL
	}
	minutes, err := strconv.Atoi(val)
	if err != nil {
		return agent.DefaultTTL
	}
	return time.Duration(minutes) * time.Minute
}
