package devserver

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
)

const DefaultPort = 3000

const (
	SessionPortMin = 10000
	SessionPortMax = 65000
)

var testLocalPort atomic.Int64

func SetTestLocalPort(port int) (restore func()) {
	prev := testLocalPort.Swap(int64(port))
	return func() { testLocalPort.Store(prev) }
}

func ResolveLocalPort() (int, string) {
	if p := testLocalPort.Load(); p > 0 {
		return int(p), "test override"
	}
	return DefaultPort, ""
}

func testPort() int { return int(testLocalPort.Load()) }

const pickAttempts = 64

func PickSessionPort() (int, error) {
	var lastErr error
	for i := 0; i < pickAttempts; i++ {
		port := SessionPortMin + rand.IntN(SessionPortMax-SessionPortMin)
		if portAnswers(port) {
			continue
		}
		if err := bindable(port); err != nil {
			lastErr = err
			continue
		}
		return port, nil
	}
	return 0, fmt.Errorf("no free port for the session's dev server in %d–%d after %d tries: %v",
		SessionPortMin, SessionPortMax, pickAttempts, lastErr)
}

func bindable(port int) error {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	_ = ln.Close()
	ln, err = net.Listen("tcp", net.JoinHostPort("::1", strconv.Itoa(port)))
	if errors.Is(err, syscall.EADDRINUSE) {
		return err
	}
	if err == nil {
		_ = ln.Close()
	}
	return nil
}

func WithPortEnv(base []string, port int) []string {
	if port <= 0 {
		return base
	}
	out := make([]string, 0, len(base)+1)
	for _, e := range base {
		if strings.HasPrefix(e, "PORT=") {
			continue
		}
		out = append(out, e)
	}
	return append(out, fmt.Sprintf("PORT=%d", port))
}
