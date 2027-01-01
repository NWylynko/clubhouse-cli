package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nwylynko/clubhouse-cli/boxexec"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/spf13/cobra"
)

type boxParkedError struct{ pin string }

func (e *boxParkedError) Error() string {
	return fmt.Sprintf("session %s's box is %s", e.pin, controlplane.BoxParkedLine)
}

func requireSessionBox(ctx context.Context, client *controlplane.Client, pin string) (controlplane.BoxFacts, error) {
	if pin == "" {
		return controlplane.BoxFacts{}, errors.New(notInSession)
	}
	sess, err := client.Session(ctx, pin)
	if err != nil {
		return controlplane.BoxFacts{}, err
	}
	if sess.Box == nil {
		return controlplane.BoxFacts{}, fmt.Errorf("session %s has no box — provision one with `club --box` or `club box add`", pin)
	}
	b := *sess.Box
	switch b.State {
	case controlplane.BoxRequested, controlplane.BoxProvisioning:
		return controlplane.BoxFacts{}, fmt.Errorf("session %s box is %s — wait for it to be ready", pin, b.State)
	case controlplane.BoxFailed:
		return controlplane.BoxFacts{}, fmt.Errorf("session %s box failed: %s", pin, strings.TrimSpace(b.Error))
	case controlplane.BoxReady, "":
		return b, nil
	case controlplane.BoxParked:
		return b, &boxParkedError{pin: pin}
	default:
		return controlplane.BoxFacts{}, fmt.Errorf("session %s box is not ready (state %q)", pin, b.State)
	}
}

func sessionExecClient(ctx context.Context, client *controlplane.Client, pin string) (*boxexec.Client, error) {
	d, err := client.SessionDialer(ctx, pin)
	if err != nil {
		return nil, err
	}
	return &boxexec.Client{Dialer: d}, nil
}

func remoteBoxArgv(cmd *cobra.Command, args []string) ([]string, error) {
	if dash := cmd.ArgsLenAtDash(); dash >= 0 {
		remote := args[dash:]
		if len(remote) == 0 {
			return nil, fmt.Errorf("nothing after --")
		}
		return remote, nil
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("usage: club box run <command>... (optional `--` before flagged commands)")
	}
	return args, nil
}

func runSessionBoxLogs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("club box logs takes no host argument")
	}
	pin := resolvePin(cmd)
	ctx := context.Background()
	client := controlClient(cmd)
	if _, err := requireSessionBox(ctx, client, pin); err != nil {
		return err
	}
	url, err := logsEndpoint(ctx, client, pin)
	if err != nil {
		return fmt.Errorf("session %s logs: %w", pin, err)
	}
	if url == "" {
		return fmt.Errorf("session %s has no published logs endpoint yet", pin)
	}
	src := &conductor.RemoteLogSource{URL: url}
	if err := src.Probe(); err != nil {
		return fmt.Errorf("session %s logs at %s are unreachable: %w", pin, url, err)
	}
	resp, err := httpGet(ctx, url)
	if err != nil {
		return fmt.Errorf("session %s logs at %s: %w", pin, url, err)
	}
	if resp == "" {
		return fmt.Errorf("session %s logs at %s returned no output", pin, url)
	}
	fmt.Fprint(cmd.OutOrStdout(), resp)
	return nil
}

func runSessionBoxRun(cmd *cobra.Command, args []string) error {
	argv, err := remoteBoxArgv(cmd, args)
	if err != nil {
		return err
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	go func() {
		select {
		case s := <-sigs:
			code := 128 + int(syscall.SIGTERM)
			if s == syscall.SIGINT {
				code = 128 + int(syscall.SIGINT)
			}
			cancel(exitCode{code: code})
		case <-ctx.Done():
		}
	}()
	err = runOnSessionBox(ctx, cmd, resolvePin(cmd), argv)
	var stopped exitCode
	if errors.As(context.Cause(ctx), &stopped) {
		return stopped
	}
	return err
}

func runOnSessionBox(ctx context.Context, cmd *cobra.Command, pin string, argv []string) error {
	client := controlClient(cmd)
	if _, err := requireSessionBox(ctx, client, pin); err != nil {
		return err
	}
	execClient, err := sessionExecClient(ctx, client, pin)
	if err != nil {
		return err
	}
	_, err = execClient.Run(ctx, argv, os.Stdin, cmd.OutOrStdout(), cmd.ErrOrStderr())
	var remote *boxexec.ExitError
	if errors.As(err, &remote) {
		return exitCode{code: remote.Code, msg: remote.Error()}
	}
	return err
}

func runSessionBoxRm(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("club box rm takes no host argument")
	}
	yes, _ := cmd.Flags().GetBool("yes")
	if !yes {
		if !isCharDevice(os.Stdin) || !isCharDevice(os.Stdout) {
			return fmt.Errorf("refusing to remove the box without a TTY — pass --yes to confirm")
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Remove the session's box? The session keeps running. [y/N] ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return err
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
		default:
			return fmt.Errorf("cancelled")
		}
	}
	pin := resolvePin(cmd)
	ctx := context.Background()
	client := controlClient(cmd)
	box, err := requireSessionBox(ctx, client, pin)
	var parked *boxParkedError
	switch {
	case errors.As(err, &parked):
	case err != nil:
		return err
	default:
		shutDownBox(ctx, cmd, client, pin, box)
	}
	if err := client.DestroyBox(ctx, pin); err != nil {
		return fmt.Errorf("destroy the session box: %w", err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "removed the box from session %s\n", pin)
	return nil
}

func shutDownBox(ctx context.Context, cmd *cobra.Command, client *controlplane.Client, pin string, box controlplane.BoxFacts) {
	execClient, err := sessionExecClient(ctx, client, pin)
	if err == nil {
		if err := execClient.Shutdown(ctx); err != nil && box.Provider == controlplane.BoxProviderBYO {
			fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not signal the box to shut down: %v\n", err)
		}
	} else if box.Provider == controlplane.BoxProviderBYO {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not reach the box to shut down: %v\n", err)
	}
}

func httpGet(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("answered %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	return string(b), nil
}
