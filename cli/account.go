package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/nwylynko/clubhouse-cli/account"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/spf13/cobra"
)

func newLoginCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "login",
		Short: "Sign in to Clubhouse (needed only for a managed box)",
		Long: "Signs this machine in to your Clubhouse account. Only a managed box needs it: " +
			"joining a session, mesh sessions and boxes you bring yourself never do. " +
			"Opens your browser when there is one; over SSH, or with --code, prints a code to enter at clubhouse.sh/device.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			codeOnly, _ := cmd.Flags().GetBool("code")
			return signIn(cmd.Context(), cmd, codeOnly)
		},
	}
	c.Flags().Bool("code", false, "sign in by entering a code on any device instead of opening a browser here")
	return c
}

func signIn(ctx context.Context, cmd *cobra.Command, codeOnly bool) error {
	sess := account.Open(controlClient(cmd))
	res, err := sess.Login(ctx, account.LoginOptions{Out: cmd.OutOrStdout(), CodeOnly: codeOnly})
	if err != nil {
		return fmt.Errorf("sign in: %w", err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "signed in (account %s; saved in the %s)\n", res.AccountID, storeName(res.Store))
	return nil
}

func storeName(kind string) string {
	if kind == account.StoreKeychain {
		return "system keychain"
	}
	return "file under ~/.club/account — no keychain was available"
}

func newLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Sign this machine out and revoke its sign-in on the server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			err := account.Open(controlClient(cmd)).Logout(cmd.Context())
			if errors.Is(err, account.ErrNotSignedIn) {
				fmt.Fprintln(cmd.OutOrStdout(), "not signed in")
				return nil
			}
			if err != nil {
				return fmt.Errorf("sign out: %w (nothing was removed from this machine)", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "signed out")
			return nil
		},
	}
}

func newAuthCmd() *cobra.Command {
	auth := &cobra.Command{Use: "auth", Short: "Your Clubhouse sign-in"}
	auth.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show whether this machine is signed in, and where the sign-in is stored",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return authStatus(cmd.Context(), cmd.OutOrStdout(), controlClient(cmd))
		},
	})
	return auth
}

func authStatus(ctx context.Context, out io.Writer, client *controlplane.Client) error {
	sess := account.Open(client)
	saved, kind, ok := sess.Status()
	if !ok {
		fmt.Fprintln(out, "not signed in — run `club login` (only a managed box needs it)")
		return nil
	}
	tok, err := sess.AccessToken(ctx)
	if errors.Is(err, controlplane.ErrAccountRequired) {
		fmt.Fprintln(out, "this machine's sign-in was revoked — run `club login` again")
		return nil
	}
	if err != nil {
		fmt.Fprintf(out, "signed in as account %s (stored in the %s), but the control plane could not confirm it: %v\n",
			saved.AccountID, storeName(kind), err)
		return nil
	}
	info, err := client.WhoAmI(ctx, tok)
	if err != nil {
		return err
	}
	line := fmt.Sprintf("signed in as account %s on device %q (stored in the %s)", info.AccountID, info.DeviceName, storeName(kind))
	if info.Suspended {
		line += " — this account is suspended and cannot start managed boxes"
	}
	fmt.Fprintln(out, line)
	return nil
}

func ensureSignedInForBox(ctx context.Context, cmd *cobra.Command, explicit bool) (bool, error) {
	client := controlClient(cmd)
	sess := account.Open(client)
	if _, _, ok := sess.Status(); ok {
		client.Account = sess.AccessToken
		return true, nil
	}
	out := cmd.OutOrStdout()
	if !interactive(cmd) {
		if explicit {
			return false, errors.New("a managed box needs you to be signed in: run `club login` first, or start a mesh session with --box=false")
		}
		fmt.Fprintln(out, "not signed in, so starting a mesh session (no managed box). Run `club login` to get a box next time.")
		return false, nil
	}
	fmt.Fprint(out, "A managed box needs a Clubhouse account. Sign in now? [Y/n — n starts a mesh session] ")
	var answer string
	_, _ = fmt.Fscanln(cmd.InOrStdin(), &answer)
	if a := strings.ToLower(strings.TrimSpace(answer)); a == "n" || a == "no" {
		fmt.Fprintln(out, "starting a mesh session")
		return false, nil
	}
	if err := signIn(ctx, cmd, false); err != nil {
		return false, err
	}
	client.Account = sess.AccessToken
	return true, nil
}
