//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const listenHint = "kaji daemon config set control_center.listen 0.0.0.0:6768"

// controlLink is what kaji control link prints with --json.
type controlLink struct {
	protocol.CreateControlLinkResponse
	// Link is the address with the token in it, the one the QR code shows.
	Link string `json:"link"`
}

func newControlLinkCmd() *cobra.Command {
	var name, network, base string
	var days int
	cmd := &cobra.Command{
		Use:   "link",
		Short: "Make a link that opens the control page on a phone",
		Long: "Make a link, with a QR code, that opens the control page and the status page on a phone or another computer. The link signs its device in: whoever has it can read the hosts, sessions and tasks until it expires, but cannot change anything or open a session. Revoke it with kaji daemon devices revoke ID.\n\n" +
			"The pages have to be open to the network first: " + listenHint + " serves only these pages on every address of this computer, and a Tailscale or LAN address in place of 0.0.0.0 only there. Behind a reverse proxy, --url is the address it serves.",
		Example: "  kaji control link --name \"My phone\"\n  kaji control link --via lan --days 7\n  kaji control link --url https://desk.example.ts.net",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if days < 1 || days > protocol.MaxControlLinkDays {
				return fmt.Errorf("--days must be from 1 to %d", protocol.MaxControlLinkDays)
			}
			if network != "" && !slices.Contains([]string{protocol.PageNetworkTailscale, protocol.PageNetworkLAN, protocol.PageNetworkPublic}, network) {
				return errors.New("--via takes tailscale, lan or public")
			}
			if base != "" {
				u, err := url.Parse(base)
				if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
					return errors.New("--url must be an http or https address")
				}
				base = strings.TrimSuffix(strings.TrimRight(base, "/"), protocol.ControlPath) + protocol.ControlPath
			}
			return withControlCenter(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.ControlPages {
					return fmt.Errorf("the daemon %s is too old for kaji control link; update it first", cl.ServerInfo().Version)
				}
				// Checked before the link is made, so that none is left that nobody can use.
				pages, err := cl.ControlPages(ctx)
				if err != nil {
					return err
				}
				page, err := choosePage(pages, network, base)
				if err != nil {
					return err
				}
				res, err := cl.CreateControlLink(ctx, protocol.CreateControlLinkRequest{Name: name, ExpiresInDays: days})
				if err != nil {
					return err
				}
				out := controlLink{CreateControlLinkResponse: res, Link: page.URL + protocol.ControlLinkFragment + res.Token}
				cmdutil.PrintOutputIDs(out, []string{out.Link}, func() { printControlLink(out, page, base == "") })
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "Name of the device, as kaji daemon devices list shows it")
	f.IntVar(&days, "days", protocol.DefaultControlLinkDays, fmt.Sprintf("Days until the link expires (max %d)", protocol.MaxControlLinkDays))
	f.StringVar(&network, "via", "", "Network of the address in the link: tailscale, lan or public (default: the first of these there is)")
	f.StringVar(&base, "url", "", "Address of a reverse proxy in front of the pages, instead of the daemon's own")
	return cmd
}

// choosePage picks the address for the link.
func choosePage(pages protocol.ControlPages, network, base string) (protocol.ControlPageURL, error) {
	switch {
	case base != "":
		return protocol.ControlPageURL{URL: base}, nil
	case pages.Error != "":
		return protocol.ControlPageURL{}, fmt.Errorf("the pages are not open on %s: %s", pages.Listen, pages.Error)
	case !pages.Reachable():
		return protocol.ControlPageURL{}, errors.New("no other device can open the pages yet; run " + listenHint)
	case network == "":
		return pages.URLs[0], nil
	}
	for _, p := range pages.URLs {
		if p.Network == network {
			return p, nil
		}
	}
	return protocol.ControlPageURL{}, fmt.Errorf("the pages have no %s address; kaji control status lists those there are", network)
}

func printControlLink(link controlLink, page protocol.ControlPageURL, ownAddress bool) {
	if qr, err := cmdutil.TerminalQR(link.Link); err == nil {
		fmt.Println(qr)
	}
	fmt.Println(link.Link)
	fmt.Println()
	if ownAddress && len(link.Pages.URLs) > 1 {
		fmt.Println("The same token works at the other addresses:")
		for _, p := range link.Pages.URLs {
			if p.URL != page.URL {
				fmt.Printf("  %s (%s)\n", p.URL, p.Network)
			}
		}
		fmt.Println()
	}
	expires := ""
	if link.Principal.ExpiresAt != nil {
		expires = " until " + link.Principal.ExpiresAt.Local().Format(time.DateOnly)
	}
	fmt.Printf("Whoever has this link can read the control and status pages%s. It is shown only once. To revoke it: kaji daemon devices revoke %s\n", expires, link.Principal.ID)
	if strings.HasPrefix(page.URL, "http://") && page.Network != protocol.PageNetworkTailscale {
		fmt.Fprintln(os.Stderr, "Warning: this address is plain HTTP, so others on the network could read the token and the pages. Tailscale encrypts them.")
	}
}

// printPages lists the addresses of the pages, without a token.
func printPages(pages protocol.ControlPages) {
	if pages.Error != "" {
		fmt.Printf("The pages are not open on %s: %s\n", pages.Listen, pages.Error)
	}
	for _, p := range pages.URLs {
		fmt.Printf("Control page: %s (%s)\n", p.URL, p.Network)
	}
	if pages.Reachable() {
		fmt.Println("To open it on another device: kaji control link")
	} else if pages.Error == "" {
		fmt.Println("To open it on another device, run " + listenHint + " and then kaji control link")
	}
}
