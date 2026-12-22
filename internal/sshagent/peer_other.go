//go:build !darwin && !linux

package sshagent

import "net"

// PeerPID has no portable implementation; callers treat 0 as unknown.
func PeerPID(net.Conn) int {
	return 0
}

func processName(int) string {
	return ""
}
