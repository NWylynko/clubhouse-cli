package hoststart_test

import (
	"io"
	"net"
	"net/http"
	"os"
	"testing"

	"github.com/nwylynko/clubhouse-cli/internal/testhome"
)

const devListenEnv = "CLUB_HOSTSTARTTEST_LISTEN"

const devServeEnv = "CLUB_HOSTSTARTTEST_SERVE"

func TestMain(m *testing.M) {
	if port := os.Getenv(devListenEnv); port != "" && os.Getenv("CLUB_DEVSERVER_GUARD") == "" {
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
		if err != nil {
			os.Exit(3)
		}
		for {
			c, err := ln.Accept()
			if err != nil {
				os.Exit(0)
			}
			_ = c.Close()
		}
	}
	if answer := os.Getenv(devServeEnv); answer != "" && os.Getenv("CLUB_DEVSERVER_GUARD") == "" {
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", os.Getenv("PORT")))
		if err != nil {
			os.Exit(3)
		}
		_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, answer)
		}))
		os.Exit(0)
	}
	testhome.Main(m)
}
