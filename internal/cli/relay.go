package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/apiclient"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var newRelayClient = apiclient.FromEnvironment

// relayWatchPolls and relayWatchEvery bound how long connect watches the new
// connection for an admission answer: a count of polls, not a deadline.
var (
	relayWatchPolls = 40
	relayWatchEvery = 250 * time.Millisecond
)

// readRelayPassword asks for the admission password on the terminal without
// echo. The tests replace it.
var readRelayPassword = func(cmd *cobra.Command) (string, error) {
	f, ok := cmd.InOrStdin().(*os.File)
	if !ok {
		return "", errors.New("no terminal to ask for the relay password")
	}
	fmt.Fprint(cmd.ErrOrStderr(), "Relay password: ")
	raw, e := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(cmd.ErrOrStderr())
	if e != nil {
		return "", errors.New("could not read relay password")
	}
	if len(raw) > 4096 {
		return "", errors.New("relay password exceeds 4096 bytes")
	}
	return string(raw), nil
}

// watchAdmission follows a fresh connection until the relay admits it, denies
// it or the polls run out, and returns the last status seen.
func watchAdmission(ctx context.Context, c *apiclient.Client, status api.RelayStatus) (api.RelayStatus, error) {
	for i := 0; i < relayWatchPolls && status.State == "retrying"; i++ {
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(relayWatchEvery):
		}
		next, e := c.RelayStatus(ctx)
		if e != nil {
			return status, e
		}
		status = next
	}
	return status, nil
}

func addRelayCommand(root *cobra.Command) {
	relay := &cobra.Command{Use: "relay", Short: "Connect to a relay and manage paired devices from the local host"}
	var clientID, provider string
	var newID, passwordStdin bool
	connect := &cobra.Command{Use: "connect ORIGIN", Short: "Save and enable the outbound relay connection", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		req := api.RelayConnectRequest{Origin: args[0], ClientID: clientID, NewID: newID, Provider: provider}
		if passwordStdin {
			raw, e := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 4098))
			if e != nil {
				return errors.New("could not read relay password")
			}
			if len(raw) > 4097 {
				return errors.New("relay password exceeds 4096 bytes")
			}
			pass := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
			if len(pass) > 4096 {
				return errors.New("relay password exceeds 4096 bytes")
			}
			req.Password = &pass
		}
		c, e := newRelayClient()
		if e != nil {
			return e
		}
		status, e := c.RelayConnect(cmd.Context(), req)
		if e != nil {
			return e
		}
		if status.State == "provider_required" {
			fmt.Fprintln(cmd.ErrOrStderr(), "Choose one configured provider:")
			for _, p := range status.Providers {
				fmt.Fprintf(cmd.ErrOrStderr(), "  --provider %q (%q)\n", p.ID, p.Name)
			}
			return errors.New("run omo relay connect again with --provider")
		}
		if status.State == "sign_in_pending" {
			signInContext, stopSignIn := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stopSignIn()
			fmt.Fprintln(cmd.OutOrStdout(), "Open this sign-in URL in your browser:")
			fmt.Fprintln(cmd.OutOrStdout(), status.SignInURL)
			fmt.Fprintln(cmd.OutOrStdout(), "Waiting for sign-in; press Ctrl+C to cancel.")
			if status, e = watchRelaySignIn(signInContext, c, status); e != nil {
				return e
			}
		}
		if status.Mode != "oidc" && req.Password == nil && inputIsTerminal(cmd.InOrStdin()) {
			if status, e = watchAdmission(cmd.Context(), c, status); e != nil {
				return e
			}
			if status.State == "admission_denied" {
				fmt.Fprintln(cmd.ErrOrStderr(), "The relay requires a password.")
				pass, e := readRelayPassword(cmd)
				if e != nil {
					return e
				}
				req.Password = &pass
				if status, e = c.RelayConnect(cmd.Context(), req); e != nil {
					return e
				}
				if status, e = watchAdmission(cmd.Context(), c, status); e != nil {
					return e
				}
			}
		}
		printRelayStatus(cmd, status)
		return nil
	}}
	connect.Flags().StringVar(&provider, "provider", "", "Configured OIDC provider id (automatic when only one exists)")
	connect.Flags().StringVar(&clientID, "client-id", "", "Persistent routing name (otherwise reuse or generate)")
	connect.Flags().BoolVar(&newID, "new-id", false, "Explicitly generate a new routing name, keeping the host key")
	connect.Flags().BoolVar(&passwordStdin, "password-stdin", false, "Read relay admission password from standard input")
	connect.MarkFlagsMutuallyExclusive("client-id", "new-id", "provider")
	connect.MarkFlagsMutuallyExclusive("provider", "password-stdin")
	status := &cobra.Command{Use: "status", Short: "Show connection, route and host fingerprint", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		c, e := newRelayClient()
		if e != nil {
			return e
		}
		status, e := c.RelayStatus(cmd.Context())
		if e != nil {
			return e
		}
		printRelayStatus(cmd, status)
		return nil
	}}
	disconnect := &cobra.Command{Use: "disconnect", Short: "Disable reconnection and close live relay work; retain paired devices", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		c, e := newRelayClient()
		if e != nil {
			return e
		}
		if e = c.RelayDisconnect(cmd.Context()); e != nil {
			return e
		}
		fmt.Fprintln(cmd.OutOrStdout(), "Relay disabled; paired devices retained.")
		return nil
	}}
	pair := &cobra.Command{Use: "pair", Short: "Authorize one local pairing ceremony"}
	begin := &cobra.Command{Use: "begin", Short: "Open one new five-minute attempt", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		c, e := newRelayClient()
		if e != nil {
			return e
		}
		if e = c.RelayPairBegin(cmd.Context()); e != nil {
			return e
		}
		fmt.Fprintln(cmd.OutOrStdout(), "New pairing ceremony opened for one attempt, for five minutes. Previous unfinished attempts are spent.")
		return nil
	}}
	pending := &cobra.Command{Use: "pending", Short: "Show the single pairing attempt (never its PIN)", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		c, e := newRelayClient()
		if e != nil {
			return e
		}
		p, e := c.RelayPairPending(cmd.Context())
		if e != nil {
			return e
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s\naid: %s\nui_id: %s\nexpires: %s\n", p.Phase, p.AID, p.UIID, p.Expires.UTC().Format("2006-01-02T15:04:05Z"))
		if p.Name != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "device name (as the device reports it): %q\n", p.Name)
		}
		return nil
	}}
	var publicKey, name string
	accept := &cobra.Command{Use: "accept PIN | accept --public-key KEY AID", Short: "Accept this proved UI using its six-digit PIN or full public key", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		aid, pin := "", ""
		if cmd.Flags().Changed("public-key") {
			if len(args) != 1 {
				return errors.New("provide either PIN or --public-key")
			}
			aid = args[0]
		} else if len(args) == 2 {
			aid, pin = args[0], args[1]
		} else {
			pin = args[0]
		}
		if !cmd.Flags().Changed("public-key") && !sixDigits(pin) {
			return errors.New("provide either PIN or --public-key")
		}
		c, e := newRelayClient()
		if e != nil {
			return e
		}
		a, e := c.RelayPairAccept(cmd.Context(), api.RelayAcceptRequest{AID: aid, PIN: pin, PublicKey: publicKey, Name: name})
		if e != nil {
			return e
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Device accepted and active.\naid: %s\nhost_fp: %s\nui_id: %s\n", a.AID, a.HostFP, a.Device.UIID)
		return nil
	}}
	accept.Flags().StringVar(&publicKey, "public-key", "", "Full unpadded base64url ML-KEM-768 public key (not a fingerprint)")
	accept.Flags().StringVar(&name, "name", "", "Local device label (default: the name the device reported)")
	cancel := &cobra.Command{Use: "cancel", Short: "Spend the current pairing slot", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		c, e := newRelayClient()
		if e != nil {
			return e
		}
		if e = c.RelayPairCancel(cmd.Context()); e != nil {
			return e
		}
		fmt.Fprintln(cmd.OutOrStdout(), "Pairing slot spent.")
		return nil
	}}
	pair.AddCommand(begin, pending, accept, cancel)
	devices := &cobra.Command{Use: "devices", Short: "List paired devices and live connection counts", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		c, e := newRelayClient()
		if e != nil {
			return e
		}
		list, e := c.RelayDevices(cmd.Context())
		if e != nil {
			return e
		}
		for _, d := range list.Devices {
			fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%q\t%s\t%d live\n", d.UIID, d.State, d.Name, d.AcceptedAt.UTC().Format("2006-01-02T15:04:05Z"), d.LiveConnections)
		}
		if len(list.Devices) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No paired devices.")
		}
		return nil
	}}
	unregister := &cobra.Command{Use: "unregister UI-ID", Short: "Revoke this device, including offline and live access", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c, e := newRelayClient()
		if e != nil {
			return e
		}
		if e = c.RelayUnregister(cmd.Context(), args[0]); e != nil {
			return e
		}
		fmt.Fprintln(cmd.OutOrStdout(), "Device revoked; its live relay work has stopped.")
		return nil
	}}
	relay.AddCommand(connect, status, disconnect, pair, devices, unregister)
	root.AddCommand(relay)
}
func printRelayStatus(cmd *cobra.Command, s api.RelayStatus) {
	label := "client_id"
	if s.Mode == "oidc" {
		label = "host_id"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s (enabled: %t)\nrelay: %s\n%s: %s\nhost_fp: %s\n", s.State, s.Enabled, s.Origin, label, s.HostID, s.HostFP)
	if s.State == "authentication_required" {
		fmt.Fprintln(cmd.OutOrStdout(), "Relay sign-in expired or is no longer valid. Run: omo relay connect "+s.Origin)
	}
	if s.State == "admission_denied" {
		fmt.Fprintln(cmd.OutOrStdout(), "The relay requires a password, and the one omo has is missing or wrong. Run: omo relay connect "+s.Origin)
	}
	if s.RetrySeconds > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "retry: %ds\n", s.RetrySeconds)
	}
}

func sixDigits(s string) bool {
	if len(s) != 6 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func watchRelaySignIn(ctx context.Context, c *apiclient.Client, status api.RelayStatus) (out api.RelayStatus, err error) {
	id := status.LoginID
	// Cancellation can arrive during either the delay or the socket request.
	// Both paths spend the pending local handoff and report the same result.
	defer func() {
		if ctx.Err() == nil || out.State != "sign_in_pending" {
			return
		}
		cancelCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = c.RelayLogin(cancelCtx, api.RelayLoginRequest{LoginID: id, Cancel: true})
		cancel()
		err = errors.New("relay sign-in cancelled")
	}()
	for status.State == "sign_in_pending" {
		timer := time.NewTimer(relayWatchEvery)
		select {
		case <-ctx.Done():
			timer.Stop()
			return status, ctx.Err()
		case <-timer.C:
		}
		next, e := c.RelayLogin(ctx, api.RelayLoginRequest{LoginID: id})
		if e != nil {
			return status, e
		}
		status = next
	}
	switch status.State {
	case "sign_in_cancelled":
		return status, errors.New("relay sign-in cancelled")
	case "sign_in_expired":
		return status, errors.New("relay sign-in expired; run omo relay connect again")
	case "sign_in_failed":
		return status, errors.New("relay sign-in failed; run omo relay connect again")
	}
	return status, nil
}
