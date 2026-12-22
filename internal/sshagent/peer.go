package sshagent

import "net"

// peerProcess identifies the process on the other end of a Unix socket.
func peerProcess(conn net.Conn) (pid int, name string) {
	pid = PeerPID(conn)
	if pid <= 0 {
		return 0, ""
	}
	return pid, processName(pid)
}
