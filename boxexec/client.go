package boxexec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

const cancelWait = time.Second

type Client struct {
	Dialer *sessionnet.Dialer
}

type connWriter struct {
	net.Conn
	mu sync.Mutex
}

func (c *connWriter) writeMsg(typ byte, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return writeMsg(c.Conn, typ, body)
}

func (c *Client) Run(ctx context.Context, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if c == nil || c.Dialer == nil {
		return -1, errors.New("boxexec: no dialer")
	}
	if len(argv) == 0 {
		return -1, errors.New("boxexec: empty argv")
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return -1, err
	}
	type result struct {
		code int
		err  error
	}
	done := make(chan result, 1)
	go func() {
		code, err := attach(conn, argv, stdin, stdout, stderr)
		done <- result{code, err}
	}()
	select {
	case r := <-done:
		_ = conn.Close()
		return r.code, r.err
	case <-ctx.Done():
	}
	closed := make(chan struct{})
	go func() {
		_ = conn.Close()
		<-done
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(cancelWait):
	}
	return -1, ctx.Err()
}

// dial returns as soon as ctx ends; Dialer.Dial can go on waiting for an answer.
func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	type result struct {
		conn net.Conn
		err  error
	}
	dialed := make(chan result, 1)
	go func() {
		conn, err := c.Dialer.Dial(ctx, Service)
		dialed <- result{conn, err}
	}()
	select {
	case r := <-dialed:
		return r.conn, r.err
	case <-ctx.Done():
		go func() {
			if r := <-dialed; r.err == nil {
				_ = r.conn.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

func attach(conn net.Conn, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	w := &connWriter{Conn: conn}
	if err := w.writeMsg(msgRun, appendArgv(nil, argv)); err != nil {
		return -1, err
	}
	if stdin != nil {
		go sendStdin(w, stdin)
	} else {
		_ = w.writeMsg(msgStdinEOF, nil)
	}

	attached, detach := context.WithCancel(context.Background())
	defer detach()
	answering := false
	for {
		typ, body, err := readMsg(conn)
		if errors.Is(err, io.EOF) {
			return 0, errors.New("boxexec: connection closed before exit status")
		}
		if err != nil {
			return -1, err
		}
		switch typ {
		case msgStdout:
			if stdout != nil {
				_, _ = stdout.Write(body)
			}
		case msgStderr:
			if stderr != nil {
				_, _ = stderr.Write(body)
			}
		case msgAlive:
			if !answering {
				answering = true
				go func() { _ = sendAlive(attached, w.writeMsg) }()
			}
		case msgExit:
			code, err := readExit(body)
			if err == nil && code != 0 {
				err = &ExitError{Code: code}
			}
			return code, err
		case msgError:
			msg, _, _ := readString(body)
			return 0, errors.New(msg)
		}
	}
}

func sendStdin(w *connWriter, stdin io.Reader) {
	buf := make([]byte, 32<<10)
	for {
		n, err := stdin.Read(buf)
		if n > 0 {
			if werr := w.writeMsg(msgStdin, buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			_ = w.writeMsg(msgStdinEOF, nil)
			return
		}
	}
}

type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("command exited with status %d", e.Code) }

func (c *Client) RunMain(ctx context.Context, argv []string) (int, error) {
	code, err := c.Run(ctx, argv, nil, os.Stdout, os.Stderr)
	if err != nil {
		return code, err
	}
	if code != 0 {
		return code, &ExitError{Code: code}
	}
	return 0, nil
}

func (c *Client) Shutdown(ctx context.Context) error {
	if c == nil || c.Dialer == nil {
		return errors.New("boxexec: no dialer")
	}
	conn, err := c.Dialer.Dial(ctx, Service)
	if err != nil {
		return err
	}
	defer conn.Close() //nolint:errcheck // closing a connection on the way out; nothing to act on
	return writeMsg(conn, msgShutdown, nil)
}
