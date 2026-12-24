package sessionnet

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"slices"
	"sync"

	"github.com/nwylynko/clubhouse-cli/logx"
)

const (
	// MAX_GREETING in cloudflare/session/src/relay-do.js (the services repo).
	maxGreeting     = 4096
	maxHeaderBytes  = 16 << 10
	maxWaitingConns = 256
)

type waitingConns struct {
	mu    sync.Mutex
	conns []net.Conn
}

func (w *waitingConns) enter(c net.Conn) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conns = append(w.conns, c)
	if len(w.conns) > maxWaitingConns {
		oldest := w.conns[0]
		w.conns = slices.Delete(w.conns, 0, 1)
		_ = oldest.Close()
		logx.New("sessionnet").Warnf("%d connections waiting — closed the oldest, from %s", maxWaitingConns, oldest.RemoteAddr())
	}
}

func (w *waitingConns) leave(c net.Conn) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if i := slices.Index(w.conns, c); i >= 0 {
		w.conns = slices.Delete(w.conns, i, i+1)
	}
}

type leaveWaitingKey struct{}

func newRelayHTTPServer(rel *Relay, onConn func(c net.Conn, leaveWaiting func())) *http.Server {
	waiting := &waitingConns{}
	return &http.Server{
		Handler:        relayHTTPHandler(rel, onConn),
		MaxHeaderBytes: maxHeaderBytes,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			waiting.enter(c)
			return context.WithValue(ctx, leaveWaitingKey{}, func() { waiting.leave(c) })
		},
		ConnState: func(c net.Conn, s http.ConnState) {
			if s == http.StateClosed {
				waiting.leave(c)
			}
		},
	}
}

func readGreeting(c net.Conn) (string, *bufio.Reader, error) {
	br := bufio.NewReaderSize(c, maxGreeting)
	line, err := br.ReadSlice('\n')
	return string(line), br, err
}
