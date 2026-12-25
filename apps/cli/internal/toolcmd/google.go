//go:build !js

package toolcmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	googleTimeout = time.Minute
	// googleConnectTimeout is a little above the four minutes the daemon waits for the browser.
	googleConnectTimeout = 4*time.Minute + 15*time.Second
	googleStartLayout    = "2006-01-02 15:04"
)

var googleProducts = []protocol.GoogleWorkProduct{protocol.GoogleWorkDrive, protocol.GoogleWorkDocs, protocol.GoogleWorkSheets, protocol.GoogleWorkSlides, protocol.GoogleWorkGmail, protocol.GoogleWorkCalendar, protocol.GoogleWorkMeet}

// NewGoogleCmd works with the Google Workspace account of the daemon, like the Google desk of the Studio screen.
func NewGoogleCmd() *cobra.Command {
	root := &cobra.Command{Use: "google", Short: "Work with the Google Workspace account connected to the daemon"}
	status := &cobra.Command{
		Use:   "status",
		Short: "Show the connected account and its access",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withGoogle(func(ctx context.Context, cl *client.Client) error {
				st, err := cl.GoogleWorkStatus(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(st, func() {
					switch {
					case st.Connected:
						fmt.Printf("Connected as %s (%s)\n", st.Email, googleAccess(st.Access))
					case st.ClientID != "":
						fmt.Println("Not connected. The OAuth client is ready, run kaji google connect.")
					default:
						fmt.Println("Not connected. Import a desktop OAuth client first: kaji google client <file.json>")
					}
				})
				return nil
			})
		},
	}
	importClient := &cobra.Command{
		Use:   "client <file.json>",
		Short: "Import the desktop OAuth client JSON from the Google Cloud console",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			return withGoogle(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.GoogleWorkImportClient(ctx, raw)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() { fmt.Println("Imported", res.ClientID) })
				return nil
			})
		},
	}
	var access protocol.GoogleWorkAccess
	connect := &cobra.Command{
		Use:   "connect",
		Short: "Connect an account in the browser",
		Long:  "Print the address of the Google consent page and wait until you finish there. Google redirects to the daemon, so open the page on the machine that runs it.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if access == (protocol.GoogleWorkAccess{}) {
				return errors.New("choose the access to ask for: --files, --mail, --events")
			}
			return connectGoogle(access)
		},
	}
	connect.Flags().BoolVar(&access.Files, "files", false, "Drive, Docs, Sheets and Slides")
	connect.Flags().BoolVar(&access.Mail, "mail", false, "Gmail")
	connect.Flags().BoolVar(&access.Events, "events", false, "Calendar and Meet")
	disconnect := &cobra.Command{
		Use:   "disconnect",
		Short: "Remove the stored account from the daemon",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withGoogle(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.GoogleWorkDisconnect(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() { fmt.Println("Disconnected") })
				return nil
			})
		},
	}
	recent := &cobra.Command{
		Use:   "recent <product>",
		Short: "List recent files, mail threads or events",
		Long:  "Products: " + googleProductNames(googleProducts),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			product, err := googleProduct(args[0])
			if err != nil {
				return err
			}
			return withGoogle(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.GoogleWorkRecent(ctx, product)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res.Items, func() {
					rows := make([][]string, len(res.Items))
					for i, it := range res.Items {
						rows[i] = []string{cmdutil.OneLine(cmdutil.OrDash(it.Title), 60), cmdutil.OneLine(cmdutil.OrDash(it.Detail), 40), cmdutil.OrDash(it.URL)}
					}
					cmdutil.PrintTable([]string{"TITLE", "DETAIL", "URL"}, rows)
				})
				return nil
			})
		},
	}
	var start string
	var duration time.Duration
	create := &cobra.Command{
		Use:     "create <product> <title...>",
		Short:   "Create a folder, document, event or meeting",
		Long:    "Create a Drive folder, a Docs, Sheets or Slides file, or a Calendar event or Meet meeting with --start. Use kaji google mail for Gmail.",
		Example: "  kaji google create docs \"Launch plan\"\n  kaji google create meet \"Release review\" --start \"2027-01-08 10:00\" --duration 45m",
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			product, err := googleProduct(args[0])
			if err != nil {
				return err
			}
			req, err := googleCreate(product, strings.Join(args[1:], " "), start, duration, time.Now())
			if err != nil {
				return err
			}
			return withGoogle(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.GoogleWorkCreate(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res.Item, func() { fmt.Printf("%s  %s\n", res.Item.Title, res.Item.URL) })
				return nil
			})
		},
	}
	create.Flags().StringVar(&start, "start", "", "Local start of an event or meeting, as \""+googleStartLayout+"\"")
	create.Flags().DurationVar(&duration, "duration", 30*time.Minute, "Length of an event or meeting, up to 24h")
	root.AddCommand(status, importClient, connect, disconnect, recent, create, newGoogleMailCmd())
	return root
}

func newGoogleMailCmd() *cobra.Command {
	root := &cobra.Command{Use: "mail", Short: "Draft and send Gmail messages"}
	var req protocol.GoogleWorkMailDraftRequest
	var bodyFile, out string
	draft := &cobra.Command{
		Use:     "draft",
		Short:   "Save a Gmail draft without sending it",
		Long:    "Save a Gmail draft without sending it. --save writes it to a file for kaji google mail send, which sends exactly this text.",
		Example: "  kaji google mail draft --to ann@example.com --subject Report --body-file report.txt --save draft.json\n  kaji google mail send draft.json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if bodyFile != "" {
				b, err := readInput(cmd.InOrStdin(), bodyFile)
				if err != nil {
					return err
				}
				req.Body = string(b)
			}
			if strings.TrimSpace(req.Body) == "" {
				return errors.New("the message is empty, pass --body or --body-file")
			}
			return withGoogle(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.GoogleWorkMailDraft(ctx, req)
				if err != nil {
					return err
				}
				if out != "" {
					b, err := json.MarshalIndent(res.Draft, "", "  ")
					if err != nil {
						return err
					}
					if err := os.WriteFile(out, append(b, '\n'), 0o600); err != nil {
						return fmt.Errorf("the draft is in Gmail, but not saved here: %w", err)
					}
				}
				cmdutil.PrintOutput(res.Draft, func() { fmt.Printf("Draft %s to %s from %s\n", res.Draft.ID, res.Draft.To, res.Draft.Account) })
				return nil
			})
		},
	}
	f := draft.Flags()
	f.StringVar(&req.To, "to", "", "Recipient")
	f.StringVar(&req.Subject, "subject", "", "Subject")
	f.StringVar(&req.Body, "body", "", "Plain text")
	f.StringVar(&bodyFile, "body-file", "", "Read the text from a file, or - for standard input")
	f.StringVar(&out, "save", "", "Write the draft to this file")
	_ = draft.MarkFlagRequired("to")
	_ = draft.MarkFlagRequired("subject")
	draft.MarkFlagsMutuallyExclusive("body", "body-file")
	send := &cobra.Command{
		Use:   "send <draft.json>",
		Short: "Send a draft saved by kaji google mail draft",
		Long:  "Send a draft saved by kaji google mail draft, or read from standard input with -. It is refused when the draft was changed in Gmail since.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := readInput(cmd.InOrStdin(), args[0])
			if err != nil {
				return err
			}
			var d protocol.GoogleWorkDraft
			if err := json.Unmarshal(b, &d); err != nil {
				return fmt.Errorf("not a saved draft: %w", err)
			}
			if d.ID == "" || d.Version == "" {
				return errors.New("not a saved draft, create one with kaji google mail draft --save")
			}
			return withGoogle(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.GoogleWorkMailSend(ctx, d)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() { fmt.Println("Sent to", d.To) })
				return nil
			})
		},
	}
	root.AddCommand(draft, newGoogleMailReviewCmd(), send)
	return root
}

func readInput(stdin io.Reader, path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(stdin)
	}
	return os.ReadFile(path)
}

func withGoogle(fn func(ctx context.Context, cl *client.Client) error) error {
	return cmdutil.WithClient(googleTimeout, func(ctx context.Context, cl *client.Client) error {
		if err := needGoogle(cl); err != nil {
			return err
		}
		return googleHint(fn(ctx, cl))
	})
}

// googleHint adds the command that fixes a missing client or account.
func googleHint(err error) error {
	var ge *protocol.GoogleWorkError
	if errors.As(err, &ge) {
		switch ge.Code {
		case protocol.GoogleWorkErrClient:
			return fmt.Errorf("%w, import one from the Google Cloud console with kaji google client <file.json>", err)
		case protocol.GoogleWorkErrAuth, protocol.GoogleWorkErrForbidden:
			return fmt.Errorf("%w, run kaji google connect", err)
		}
	}
	return err
}

func needGoogle(cl *client.Client) error {
	if !cl.ServerInfo().Features.GoogleWork {
		return errors.New("this daemon does not support Google Workspace, update it")
	}
	return nil
}

func connectGoogle(access protocol.GoogleWorkAccess) error {
	ctx, stop := cmdutil.SignalContext()
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, googleConnectTimeout)
	defer cancel()
	// The flow ID is known only after the reply, and another client may finish a flow of its own first.
	finished := make(chan protocol.GoogleWorkConnectDoneEvent, 8)
	lost := make(chan error, 1)
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{
		OnGoogleWorkConnectDone: func(ev protocol.GoogleWorkConnectDoneEvent) {
			select {
			case finished <- ev:
			default:
			}
		},
		OnDisconnect: func(err error) {
			select {
			case lost <- cmp.Or(err, errors.New("connection to daemon closed")):
			default:
			}
		},
	})
	if err != nil {
		return err
	}
	defer cl.Close()
	if err := needGoogle(cl); err != nil {
		return err
	}
	flow, err := cl.GoogleWorkConnectStart(ctx, access)
	if err != nil {
		return googleHint(err)
	}
	fmt.Fprintln(os.Stderr, "Open this page to continue:")
	fmt.Fprintln(os.Stderr, flow.AuthURL)
	for {
		select {
		case ev := <-finished:
			if ev.FlowID != flow.FlowID {
				continue
			}
			if !ev.OK {
				return errors.New(cmp.Or(ev.Error, ev.ErrorCode))
			}
			cmdutil.PrintOutput(ev, func() { fmt.Printf("Connected as %s (%s)\n", ev.Email, googleAccess(ev.Access)) })
			return nil
		case err := <-lost:
			return err
		case <-ctx.Done():
			op, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			_, err := cl.GoogleWorkConnectCancel(op, flow.FlowID)
			return errors.Join(errors.New("not connected"), err)
		}
	}
}

func googleAccess(a protocol.GoogleWorkAccess) string {
	var out []string
	for _, v := range []struct {
		on   bool
		name string
	}{{a.Files, "files"}, {a.Mail, "mail"}, {a.Events, "events"}} {
		if v.on {
			out = append(out, v.name)
		}
	}
	return cmp.Or(strings.Join(out, ", "), "no access")
}

func googleProductNames(products []protocol.GoogleWorkProduct) string {
	names := make([]string, len(products))
	for i, p := range products {
		names[i] = strings.ToLower(string(p))
	}
	return strings.Join(names, ", ")
}

func googleProduct(name string) (protocol.GoogleWorkProduct, error) {
	for _, p := range googleProducts {
		if strings.EqualFold(string(p), name) {
			return p, nil
		}
	}
	return "", fmt.Errorf("unknown product %q (use %s)", name, googleProductNames(googleProducts))
}

func googleCreate(product protocol.GoogleWorkProduct, title, start string, duration time.Duration, now time.Time) (protocol.GoogleWorkCreateRequest, error) {
	req := protocol.GoogleWorkCreateRequest{Product: product, Title: title}
	switch product {
	case protocol.GoogleWorkGmail:
		return req, errors.New("use kaji google mail draft for Gmail")
	case protocol.GoogleWorkCalendar, protocol.GoogleWorkMeet:
		if start == "" {
			return req, fmt.Errorf("--start is required, as %q", googleStartLayout)
		}
		at, err := time.ParseInLocation(googleStartLayout, start, now.Location())
		if err != nil {
			return req, fmt.Errorf("--start must look like %q", googleStartLayout)
		}
		if !at.After(now) {
			return req, errors.New("--start must be in the future")
		}
		if duration < time.Minute || duration > 24*time.Hour {
			return req, errors.New("--duration must be between 1m and 24h")
		}
		req.Start, req.DurationSec = at, int64(duration/time.Second)
	default:
		if start != "" {
			return req, errors.New("--start is only for calendar and meet")
		}
	}
	return req, nil
}
