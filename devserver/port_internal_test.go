package devserver

import (
	"net"
	"syscall"
	"testing"
)

func TestAPortHeldOnlyOnIPv6LocalhostIsNotFree(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback on this machine: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if !portAnswers(port) {
		t.Errorf("a server on [::1]:%d was not noticed", port)
	}
	if bindable(port) == nil {
		t.Errorf("port %d counts as free while a server has it on [::1]", port)
	}
}

func TestAPortBoundButNotListeningOnIPv6LocalhostIsNotFree(t *testing.T) {
	fd, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Skipf("no IPv6 on this machine: %v", err)
	}
	defer syscall.Close(fd)
	loopback := [16]byte{15: 1}
	if err := syscall.Bind(fd, &syscall.SockaddrInet6{Addr: loopback}); err != nil {
		t.Skipf("no IPv6 loopback on this machine: %v", err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	if port := sa.(*syscall.SockaddrInet6).Port; bindable(port) == nil {
		t.Errorf("port %d counts as free while a process holds it on [::1]", port)
	}
}
