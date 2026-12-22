package agent

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/rogerio/passman/internal/sshagent"
)

type Client struct {
	socketPath string
}

// stopProcess asks an agent process to shut down; tests replace it because
// their agents run inside the test process.
var stopProcess = func(pid int) error {
	if pid == os.Getpid() {
		return fmt.Errorf("refusing to stop the current process")
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}

func NewClient(socketPath string) *Client {
	return &Client{socketPath: socketPath}
}

func (c *Client) send(req *Request) (*Response, error) {
	resp, _, err := c.sendPeer(req)
	return resp, err
}

// sendPeer also returns the pid of the agent process that answered (0 when
// the platform does not tell).
func (c *Client) sendPeer(req *Request) (*Response, int, error) {
	conn, err := net.DialTimeout("unix", c.socketPath, 2*time.Second)
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close()
	// Read before the exchange: once the agent closes its end, the peer
	// credentials are gone.
	pid := sshagent.PeerPID(conn)
	conn.SetDeadline(time.Now().Add(5 * time.Second))

	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return nil, 0, err
	}

	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return nil, 0, err
	}
	return &resp, pid, nil
}

func (c *Client) Ping() bool {
	resp, err := c.send(&Request{Op: OpPing})
	return err == nil && resp.OK
}

// Version returns the running agent's version; it is empty for agents that
// predate version reporting.
func (c *Client) Version() (string, error) {
	resp, err := c.send(&Request{Op: OpPing})
	if err != nil {
		return "", err
	}
	if !resp.OK {
		return "", fmt.Errorf("agent ping: %s", resp.Error)
	}
	return resp.Version, nil
}

// Shutdown stops the running agent and waits until its socket stops
// answering. The agent zeroes its secrets and removes its sockets on SIGTERM,
// which every agent version handles; the pid comes from the socket's peer
// credentials, not from the agent's reply.
func (c *Client) Shutdown() error {
	resp, pid, err := c.sendPeer(&Request{Op: OpPing})
	if err != nil || !resp.OK {
		return nil
	}
	if pid <= 0 {
		return fmt.Errorf("cannot identify the running agent process")
	}
	if err := stopProcess(pid); err != nil {
		return fmt.Errorf("stop agent (pid %d): %w", pid, err)
	}
	for i := 0; i < 50; i++ {
		if !c.Ping() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("agent (pid %d) did not stop within 5 seconds", pid)
}

func (c *Client) Store(vaultPath string, password []byte, ttl time.Duration) error {
	resp, err := c.send(&Request{
		Op:        OpStore,
		VaultPath: vaultPath,
		Password:  password,
		TTLMillis: ttl.Milliseconds(),
	})
	if err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("agent store: %s", resp.Error)
	}
	return nil
}

func (c *Client) Retrieve(vaultPath string) ([]byte, error) {
	resp, err := c.send(&Request{
		Op:        OpRetrieve,
		VaultPath: vaultPath,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, fmt.Errorf("agent retrieve: %s", resp.Error)
	}
	return resp.Password, nil
}

func (c *Client) Lock() error {
	resp, err := c.send(&Request{Op: OpLock})
	if err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("agent lock: %s", resp.Error)
	}
	return nil
}

// EnsureAgent starts the background agent when it is not running. With a
// non-empty sshSocketPath the agent also serves the SSH agent protocol there,
// offering to unlock sshVault when a client asks for keys and none are loaded.
//
// When outdated is set and reports true for the running agent's version, that
// agent is stopped and a new one started from the current binary: an agent
// keeps running across upgrades, so without this it would keep serving SSH
// with old code (and its bugs) indefinitely.
func EnsureAgent(socketPath, sshSocketPath, sshVault string, outdated func(running string) bool) error {
	c := NewClient(socketPath)
	if running, err := c.Version(); err == nil {
		if outdated == nil || !outdated(running) {
			return nil
		}
		if err := c.Shutdown(); err != nil {
			return fmt.Errorf("replace outdated agent: %w", err)
		}
	}

	args := []string{"_agent", "--socket", socketPath}
	if sshSocketPath != "" {
		args = append(args, "--ssh-socket", sshSocketPath, "--ssh-vault", sshVault)
	}
	if err := spawnAgent(args); err != nil {
		return err
	}

	for i := 0; i < 20; i++ {
		time.Sleep(100 * time.Millisecond)
		if c.Ping() {
			return nil
		}
	}
	return fmt.Errorf("agent did not start within 2 seconds")
}

// spawnAgent runs the current binary as a detached agent; tests replace it so
// a test binary never re-executes itself.
var spawnAgent = func(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find executable: %w", err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	// Detach from the terminal session so closing the tab that started the
	// agent does not take SSH_AUTH_SOCK down with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start agent: %w", err)
	}
	return cmd.Process.Release()
}
