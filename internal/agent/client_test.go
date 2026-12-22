package agent

import (
	"os"
	"testing"
	"time"
)

// stubStopProcess makes Shutdown stop srv (which runs inside the test
// process) instead of signalling a real agent process.
func stubStopProcess(t *testing.T, srv *Server) *int {
	t.Helper()
	calls := 0
	orig := stopProcess
	stopProcess = func(pid int) error {
		calls++
		if pid != os.Getpid() {
			t.Errorf("expected the agent's pid %d from the socket, got %d", os.Getpid(), pid)
		}
		go srv.Stop()
		return nil
	}
	t.Cleanup(func() { stopProcess = orig })
	return &calls
}

func stubSpawnAgent(t *testing.T, fn func(args []string) error) {
	t.Helper()
	orig := spawnAgent
	spawnAgent = fn
	t.Cleanup(func() { spawnAgent = orig })
}

func TestServer_PingReportsVersion(t *testing.T) {
	srv, client := testServer(t)
	srv.Version = "1.2.3"

	got, err := client.Version()
	if err != nil || got != "1.2.3" {
		t.Errorf("Version() = %q, %v; want 1.2.3", got, err)
	}
}

func TestClient_ShutdownStopsTheAgent(t *testing.T) {
	srv, client := testServer(t)
	calls := stubStopProcess(t, srv)

	if err := client.Shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if *calls != 1 {
		t.Errorf("expected one stop, got %d", *calls)
	}
	if client.Ping() {
		t.Error("agent still answers after shutdown")
	}
}

func TestClient_ShutdownWithoutAgentIsANoop(t *testing.T) {
	client := NewClient(shortSocketPath(t))
	orig := stopProcess
	stopProcess = func(int) error { t.Fatal("nothing to stop"); return nil }
	t.Cleanup(func() { stopProcess = orig })

	if err := client.Shutdown(); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestEnsureAgent_KeepsAgentThatIsNotOutdated(t *testing.T) {
	srv, _ := testServer(t)
	srv.Version = "0.9.1"
	calls := stubStopProcess(t, srv)
	stubSpawnAgent(t, func([]string) error {
		t.Fatal("no new agent expected")
		return nil
	})

	var seen string
	err := EnsureAgent(srv.socketPath, "", "", func(running string) bool {
		seen = running
		return false
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen != "0.9.1" || *calls != 0 {
		t.Errorf("expected the running version to be checked and kept, saw %q, %d stops", seen, *calls)
	}
}

// The agent outlives upgrades. An old one kept serving SSH with code that no
// longer reloaded expired keys, so ssh failed after the unlock dialog.
func TestEnsureAgent_ReplacesOutdatedAgent(t *testing.T) {
	old, client := testServer(t)
	vaultPath := writeTestVault(t, "pw")
	if err := client.Store(vaultPath, []byte("pw"), time.Minute); err != nil {
		t.Fatal(err)
	}
	stubStopProcess(t, old)

	var fresh *Server
	stubSpawnAgent(t, func(args []string) error {
		if old.socketPath != args[2] {
			t.Errorf("new agent must use the same socket, got args %v", args)
		}
		<-old.Done()
		fresh = NewServer(old.socketPath)
		fresh.Version = "0.9.1"
		go fresh.Start()
		return nil
	})
	t.Cleanup(func() {
		if fresh != nil {
			fresh.Stop()
		}
	})

	if err := EnsureAgent(old.socketPath, "", "", func(running string) bool { return running == "" }); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if got, err := client.Version(); err != nil || got != "0.9.1" {
		t.Fatalf("expected the new agent to answer, got %q, %v", got, err)
	}
	if _, err := client.Retrieve(vaultPath); err == nil {
		t.Error("the old agent's cached passwords must not survive the restart")
	}
}

func TestEnsureAgent_StartsAgentWhenNoneRuns(t *testing.T) {
	sock := shortSocketPath(t)
	var srv *Server
	stubSpawnAgent(t, func([]string) error {
		srv = NewServer(sock)
		go srv.Start()
		return nil
	})
	t.Cleanup(func() {
		if srv != nil {
			srv.Stop()
		}
	})

	if err := EnsureAgent(sock, "", "", func(string) bool { t.Fatal("no agent to check"); return true }); err != nil {
		t.Fatal(err)
	}
	if !NewClient(sock).Ping() {
		t.Error("expected a running agent")
	}
}
