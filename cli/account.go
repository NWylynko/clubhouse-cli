package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/nwylynko/clubhouse-cli/account"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/spf13/cobra"
)

const accountOptional = "An account is optional: joining and starting sessions never need one. " +
	"Signing in lets your teammates see a ✓ next to your name."

func newLoginCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "login",
		Short: "Sign this computer in to your Clubhouse account (optional)",
		Long: "Signs this computer in to your Clubhouse account. " + accountOptional + "\n\n" +
			"Opens your browser when there is one; over SSH, or with --code, prints a code to type at clubhouse.sh/device.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			codeOnly, _ := cmd.Flags().GetBool("code")
			browserOnly, _ := cmd.Flags().GetBool("browser")
			if codeOnly && browserOnly {
				return errors.New("pass --code or --browser, not both")
			}
			client := controlClient(cmd)
			res, err := account.Open(client).Login(cmd.Context(), account.LoginOptions{Out: cmd.OutOrStdout(), CodeOnly: codeOnly, BrowserOnly: browserOnly})
			if errors.Is(err, controlplane.ErrAccountsUnavailable) {
				fmt.Fprintln(cmd.OutOrStdout(), "accounts are not available on this control plane; nothing else is affected")
				return nil
			}
			if err != nil {
				return fmt.Errorf("sign in: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "signed in as %s (saved in the %s)\n", nameOr(res.DisplayName), storeName(res.Store))
			return nil
		},
	}
	c.Flags().Bool("code", false, "sign in by typing a code on any device instead of opening a browser here")
	c.Flags().Bool("browser", false, "sign in through a browser on this computer, even where club would not try one")
	return c
}

func newLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Sign this computer out, revoking its sign-in on the server first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			err := account.Open(controlClient(cmd)).Logout(cmd.Context())
			switch {
			case errors.Is(err, account.ErrNotSignedIn):
				fmt.Fprintln(cmd.OutOrStdout(), "not signed in")
				return nil
			case err != nil:
				return fmt.Errorf("sign out: %w", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "signed out")
			return nil
		},
	}
}

func newWhoAmICmd() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Say who this computer is signed in as",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			who, err := account.Open(controlClient(cmd)).WhoAmI(cmd.Context())
			if errors.Is(err, account.ErrNotSignedIn) || errors.Is(err, controlplane.ErrAccountsUnavailable) {
				fmt.Fprintln(cmd.OutOrStdout(), "not signed in")
				return nil
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "signed in as %s ✓\n", nameOr(who.DisplayName))
			return nil
		},
	}
}

func newAuthCmd() *cobra.Command {
	auth := &cobra.Command{Use: "auth", Short: "This computer's Clubhouse sign-in"}
	auth.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show whether this computer is signed in, as which device, and where the sign-in is stored",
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
		fmt.Fprintln(out, "not signed in · `club login` (optional)")
		return nil
	}
	who, err := sess.WhoAmI(ctx)
	if errors.Is(err, account.ErrNotSignedIn) {
		fmt.Fprintln(out, "this computer's sign-in was revoked; run `club login` to sign in again")
		return nil
	}
	if err != nil {
		fmt.Fprintf(out, "signed in as %s (stored in the %s), but the control plane could not confirm it: %v\n",
			nameOr(saved.DisplayName), storeName(kind), err)
		return nil
	}
	fmt.Fprintf(out, "signed in as %s ✓\n  account  %s\n  device   %s\n  stored   %s\n",
		nameOr(who.DisplayName), who.AccountID, who.DeviceName, storeName(kind))
	return nil
}

func storeName(kind string) string {
	if kind == account.StoreKeychain {
		return "system keychain"
	}
	return "file " + account.Dir() + " (no keychain was available)"
}

func nameOr(name string) string {
	if name == "" {
		return "(no name set at clubhouse.sh/account)"
	}
	return name
}

// SignedInLine is the first-run wizard's one quiet line. It reads only what is
// saved on this computer, so it never waits on the network or prompts.
func signedInLine(client *controlplane.Client) string {
	saved, _, ok := account.Open(client).Status()
	if !ok {
		return "not signed in · `club login` (optional)"
	}
	return "signed in as " + nameOr(saved.DisplayName)
}
