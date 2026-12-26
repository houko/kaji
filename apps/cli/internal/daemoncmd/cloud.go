//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/term"
)

// cloudTimeout covers requests for which the daemon asks a provider or a node.
const cloudTimeout = 2 * time.Minute

// NewCloudCmd creates and destroys machines in public clouds that run a kaji daemon and take placed work.
func NewCloudCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cloud",
		Short: "Run work on machines that Kaji creates in your cloud account and destroys when they are idle",
		Long: `Run work on machines that Kaji creates in your cloud account and destroys when they are idle.

A cloud node is a virtual machine with its own kaji daemon. It joins the connected hosts, so placement can put work on it. The daemon that created it keeps your credentials, watches the node and destroys it after it was idle for the time you chose. It can do so only while it runs itself: a node whose daemon is off goes on costing money.

A node costs money only after you accept its price, or once you approved the pool: ` + "`kaji cloud pool enable`" + ` lets the daemon create nodes of listed machine types for work that no host has room for.

Every provider has a daily budget, 30 USD per UTC day unless cloud.<provider>.daily_budget_usd says otherwise. A node that you approve has to fit into it for whole days. Nodes of the pool take what is left and stop when it is used up.

cloud.<provider> in config.yaml also holds region, instance_type, allowed_types, images and image, and cloud_pool holds what only the pool needs. Change them with "kaji daemon config set".`,
	}
	cmd.AddCommand(newCloudListCmd(), newCloudPoolCmd(), newCloudLoginCmd(), newCloudLogoutCmd(), newCloudQuoteCmd(), newCloudApproveCmd(), newCloudCreateCmd(), newCloudDestroyCmd())
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func newCloudListCmd() *cobra.Command {
	return &cobra.Command{
		Use: "list", Aliases: []string{"ls", "status"},
		Short: "List the cloud nodes and the providers with credentials",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.CloudStatus(ctx)
				if err != nil {
					return err
				}
				ids := make([]string, len(st.Nodes))
				for i, n := range st.Nodes {
					ids[i] = n.ID
				}
				cmdutil.PrintOutputIDs(st, ids, func() { printCloudStatus(st, time.Now()) })
				return nil
			})
		},
	}
}

// poolLine says whether the daemon creates nodes by itself.
func poolLine(p protocol.CloudPoolStatus) string {
	switch {
	case !p.Enabled:
		return "Pool: off; approve its machine types and budget with `kaji cloud pool enable`"
	case p.Blocked != "":
		return "Pool: on, but creates no node now: " + p.Blocked
	}
	return "Pool: on, at most " + protocol.FormatUSD(p.HourlyCapUSD) + " USD per hour at " + p.Provider
}

// budgetLine says what a provider costs today.
func budgetLine(b *protocol.CloudBudget) string {
	if b == nil {
		return "Budget: unknown, as what the nodes have cost could not be read; see `kaji daemon logs`"
	}
	line := fmt.Sprintf("Budget: %.2f of %s USD spent today, %.2f USD per hour now", b.SpentUSD, protocol.FormatUSD(b.DailyUSD), b.HourlyUSD)
	if b.Images > 0 {
		line += fmt.Sprintf(", with %d stored images of %d GB", b.Images, b.ImagesGB)
	}
	return line
}

func newCloudPoolCmd() *cobra.Command {
	show := func(cmd *cobra.Command, args []string) error {
		return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
			st, err := cl.CloudStatus(ctx)
			if err != nil {
				return err
			}
			p, err := cloudProvider(st, st.Pool.Provider)
			if err != nil {
				return err
			}
			out := struct {
				protocol.CloudPoolStatus
				Budget *protocol.CloudBudget `json:"budget,omitempty"`
			}{st.Pool, p.Budget}
			cmdutil.PrintOutput(out, func() {
				fmt.Printf("%s\n%s\n\n", poolLine(st.Pool), budgetLine(p.Budget))
				rows := make([][]string, len(st.Pool.Settings))
				for i, s := range st.Pool.Settings {
					rows[i] = []string{s.Path, s.Value, s.Source}
				}
				cmdutil.PrintTable([]string{"SETTING", "VALUE", "FROM"}, rows)
				fmt.Println("\nChange one with: kaji daemon config set <setting> <value>")
			})
			return nil
		})
	}
	cmd := &cobra.Command{
		Use:   "pool",
		Short: "Show the budget and the settings of the nodes that Kaji creates by itself",
		Args:  cobra.NoArgs,
		RunE:  show,
	}
	enable := &cobra.Command{
		Use:   "enable",
		Short: "Let the daemon create nodes for waiting work within the budget",
		Long: `Let the daemon create nodes for waiting work within the budget.

This approves the machine types and the caps that the command shows, once for all nodes. The daemon stops before a cap is passed, and asks nobody as long as it stays below.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseAgentApproval(); err != nil {
				return err
			}
			return editConfigAndApply(func(mgr *config.Manager) error {
				cfg := mgr.Config()
				p, _, err := cfg.CloudPool.Resolve(cfg.Cloud)
				if err != nil {
					return err
				}
				if !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
					types := slices.Sorted(maps.Keys(p.Types))
					fmt.Printf("Machine types: %s, at %s in %s\nAt most:       %s USD per day and %s USD per hour, all nodes there together, plus traffic\nIdle nodes:    destroyed after %s\n",
						strings.Join(types, ", "), p.Provider, p.Region, protocol.FormatUSD(p.DailyCapUSD), protocol.FormatUSD(p.HourlyCapUSD), p.IdleDestroy)
				}
				_, err = mgr.SetConfigValue("cloud_pool.enabled", true)
				return err
			})
		},
	}
	disable := &cobra.Command{
		Use:   "disable",
		Short: "Create no more nodes without asking; existing ones stay until they are idle",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return editConfigAndApply(func(mgr *config.Manager) error {
				_, err := mgr.UnsetConfigValue("cloud_pool.enabled")
				return err
			})
		},
	}
	cmd.AddCommand(enable, disable)
	return cmd
}

func printCloudStatus(st protocol.CloudStatus, now time.Time) {
	fmt.Printf("%s\n\n", poolLine(st.Pool))
	providers := make([][]string, len(st.Providers))
	for i, p := range st.Providers {
		login := "-"
		if p.Configured {
			login = "stored"
		}
		budget, spent, reserved, hourly := "-", "-", "-", "-"
		if b := p.Budget; b != nil {
			budget, spent, reserved, hourly = formatUSD(b.DailyUSD), formatUSD(b.SpentUSD), formatUSD(b.ReservedUSD), formatUSD(b.HourlyUSD)
			if b.Uncounted > 0 {
				spent += fmt.Sprintf(" + %d without a USD price", b.Uncounted)
			}
		}
		providers[i] = []string{p.ID, p.Name, login, p.Region, p.InstanceType, cmdutil.OrDash(p.Image), budget, spent, hourly, reserved}
	}
	cmdutil.PrintTable([]string{"PROVIDER", "NAME", "CREDENTIALS", "DEFAULT REGION", "DEFAULT TYPE", "DEFAULT IMAGE", "BUDGET/DAY", "SPENT TODAY", "PER HOUR", "IF ALL RUN ON"}, providers)
	fmt.Println()
	if len(st.Nodes) == 0 {
		fmt.Println("No cloud nodes")
		return
	}
	rows := make([][]string, len(st.Nodes))
	for i, n := range st.Nodes {
		idle := "-"
		if n.IdleSince != nil && n.Phase == protocol.CloudNodeReady {
			idle = now.Sub(*n.IdleSince).Round(time.Minute).String()
		}
		rows[i] = []string{n.ID, cmdutil.OrDash(n.Spec.Name), n.Spec.Provider, n.Spec.Region, n.Spec.InstanceType, string(n.Phase), formatCloudPrice(n.Price), idle, cmdutil.OrDash(strings.ReplaceAll(n.Spec.Layers, ",", " ")), cmdutil.OrDash(nodeDetail(n))}
	}
	cmdutil.PrintTable([]string{"ID", "NAME", "PROVIDER", "REGION", "TYPE", "PHASE", "PRICE", "IDLE", "TOOLCHAINS", "DETAIL"}, rows)
}

// nodeDetail is what the user has to know about a node: why it failed, what it does and what it lacks.
func nodeDetail(n protocol.CloudNode) string {
	detail := cmp.Or(n.Error, n.Detail)
	if n.Missing != "" {
		detail = strings.TrimPrefix(detail+"; missing: "+n.Missing, "; ")
	}
	return detail
}

func formatUSD(v float64) string { return fmt.Sprintf("%.2f USD", v) }

func formatCloudPrice(p protocol.CloudPrice) string {
	if !p.Known {
		return "unknown"
	}
	return strconv.FormatFloat(p.Hourly, 'f', -1, 64) + " " + p.Currency + "/h"
}

func newCloudLoginCmd() *cobra.Command {
	var fromEnv bool
	cmd := &cobra.Command{
		Use:   "login <provider>",
		Short: "Store a cloud provider's credentials in the daemon",
		Long: `Store a cloud provider's credentials in the daemon, which keeps them encrypted and shows them to nobody.

A terminal asks for each value without showing it. Otherwise standard input holds a JSON object with the provider's credential fields, or for gcp the service account key file itself. Use credentials that may only manage virtual machines.`,
		Example: "  kaji cloud login aws\n  kaji cloud login aws --from-env\n  kaji cloud login gcp < service-account.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The prompts come before the timeout starts.
			var p protocol.CloudProvider
			if err := cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.CloudStatus(ctx)
				if err != nil {
					return err
				}
				p, err = cloudProvider(st, args[0])
				return err
			}); err != nil {
				return err
			}
			credentials, err := readCloudCredentials(p, fromEnv, os.Stdin)
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cloudTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: p.ID, Credentials: credentials}); err != nil {
					return err
				}
				cmdutil.PrintDone("login", p.ID, "The daemon stored the credentials for "+p.Name+". The first quote shows whether the provider accepts them.")
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&fromEnv, "from-env", false, "Read the values from the provider's usual environment variables")
	return cmd
}

func cloudProvider(st protocol.CloudStatus, id string) (protocol.CloudProvider, error) {
	ids := make([]string, len(st.Providers))
	for i, p := range st.Providers {
		if p.ID == id {
			return p, nil
		}
		ids[i] = p.ID
	}
	return protocol.CloudProvider{}, fmt.Errorf("unknown cloud provider %q; choose one of %s", id, strings.Join(ids, ", "))
}

func readCloudCredentials(p protocol.CloudProvider, fromEnv bool, in *os.File) (map[string]string, error) {
	out := map[string]string{}
	if fromEnv {
		for _, f := range p.Fields {
			if out[f.Name] = os.Getenv(f.Env); out[f.Name] == "" {
				return nil, fmt.Errorf("%s is not set", f.Env)
			}
		}
		return out, nil
	}
	if term.IsTerminal(int(in.Fd())) {
		if p.ID == "gcp" {
			return nil, errors.New("a service account key is a file; run `kaji cloud login gcp < key.json`")
		}
		for _, f := range p.Fields {
			v, err := toolcmd.ReadSecretValue(in, os.Stderr, f.Label)
			if err != nil {
				return nil, err
			}
			out[f.Name] = v
		}
		return out, nil
	}
	raw, err := toolcmd.ReadSecretValue(in, os.Stderr, p.Name)
	if err != nil {
		return nil, err
	}
	if len(p.Fields) == 1 {
		out[p.Fields[0].Name] = raw
		return out, nil
	}
	if json.Unmarshal([]byte(raw), &out) != nil {
		// The parser's error could quote the credentials.
		names := make([]string, len(p.Fields))
		for i, f := range p.Fields {
			names[i] = f.Name
		}
		return nil, fmt.Errorf("standard input has to be a JSON object with the text fields %s", strings.Join(names, ", "))
	}
	return out, nil
}

func newCloudLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout <provider>",
		Short: "Make the daemon forget a cloud provider's credentials",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.CloudLogout(ctx, protocol.CloudLogoutRequest{Provider: args[0]}); err != nil {
					return err
				}
				cmdutil.PrintDone("logout", args[0], "The daemon forgot the credentials for "+args[0])
				return nil
			})
		},
	}
}

// cloudSpecFlags describe a node on the command line.
type cloudSpecFlags struct {
	spec      protocol.CloudNodeSpec
	idle      string
	setupFile string
	layers    string
}

func (f *cloudSpecFlags) bind(cmd *cobra.Command) {
	fs := cmd.Flags()
	fs.StringVar(&f.spec.Name, "name", "", "Name of the node")
	fs.StringVar(&f.spec.Region, "region", "", "Region (default: see `kaji cloud list`)")
	fs.StringVar(&f.spec.Zone, "zone", "", "Zone in the region")
	fs.StringVar(&f.spec.InstanceType, "type", "", "Machine type (default: see `kaji cloud list`)")
	fs.IntVar(&f.spec.DiskGB, "disk", 0, "Disk size in GB (default: cloud_pool.disk_gb, 40)")
	fs.StringVar(&f.spec.Subnet, "subnet", "", "Subnet of your account; for tencent VPC/SUBNET")
	fs.StringVar(&f.spec.SecurityGroup, "security-group", "", "Security group that allows SSH from the daemon; for gcp a network tag")
	fs.StringVar(&f.spec.Image, "image", "", "Image to start from: a name in cloud.<provider>.images of config.yaml, ubuntu, or at aws auto, the account's image with the most of the toolchains")
	fs.StringVar(&f.idle, "idle", "", "Destroy the node after this long without work, such as 45m, or never (default: cloud_pool.idle_destroy, 30m)")
	fs.StringVar(&f.spec.Repo, "repo", "", "Repository to clone on the node, with the toolchains its project needs")
	fs.StringVar(&f.setupFile, "setup", "", "Shell script to run on the node after its tools are installed (default: cloud_pool.setup_file)")
	fs.StringVar(&f.layers, "layers", "", "Toolchains to install, as a comma list of "+strings.Join(protocol.CloudLayers, ", ")+" (default: those of the repository)")
	fs.BoolVar(&f.spec.Exclusive, "exclusive", false, "Keep automatic placement off the node, so that only work that names it runs there")
}

func (f *cloudSpecFlags) request(provider string) (protocol.CloudQuoteRequest, error) {
	req := protocol.CloudQuoteRequest{Spec: f.spec}
	req.Spec.Provider = provider
	for l := range strings.SplitSeq(f.layers, ",") {
		if l = strings.TrimSpace(l); l != "" {
			if err := protocol.CheckCloudLayers([]string{l}); err != nil {
				return req, fmt.Errorf("--layers: %w", err)
			}
			req.Spec.Layers = protocol.JoinCloudLayers(protocol.SplitCloudLayers(req.Spec.Layers), []string{l})
		}
	}
	switch f.idle {
	case "":
	case "never":
		req.Spec.IdleMinutes = protocol.CloudIdleNever
	default:
		d, err := cmdutil.ParseDurationFlag("idle", f.idle)
		if err != nil {
			return req, err
		}
		if d < time.Minute || d%time.Minute != 0 {
			return req, errors.New("--idle takes whole minutes, or never")
		}
		req.Spec.IdleMinutes = int(d / time.Minute)
	}
	if f.setupFile != "" {
		b, err := os.ReadFile(f.setupFile)
		if err != nil {
			return req, err
		}
		req.Setup = string(b)
	}
	return req, nil
}

func printCloudQuote(q protocol.CloudQuote) {
	place := q.Spec.Region
	if q.Spec.Zone != "" {
		place += ", " + q.Spec.Zone
	}
	idle := "never destroyed by itself"
	if q.Spec.IdleMinutes > 0 {
		idle = "destroyed after " + (time.Duration(q.Spec.IdleMinutes) * time.Minute).String() + " without work"
	}
	fmt.Printf("quote:    %s, valid until %s\n", q.ID, q.ExpiresAt.Local().Format(time.TimeOnly))
	fmt.Printf("machine:  %s %s (%s), %d GB disk, %s\n", q.Spec.Provider, q.Spec.InstanceType, q.Arch, q.Spec.DiskGB, place)
	image := q.Spec.Image
	if image == protocol.CloudStockImage {
		image = "Ubuntu 24.04, on which the tools are installed first"
	}
	fmt.Printf("image:    %s\n", image)
	tools := "base tools and agent CLIs"
	if q.Spec.Layers != "" {
		tools += ", " + strings.ReplaceAll(q.Spec.Layers, ",", ", ")
	}
	if q.LayersFrom != "" {
		tools += " (" + q.LayersFrom + ")"
	}
	fmt.Printf("tools:    %s\n", tools)
	fmt.Printf("price:    %s\n", formatCloudPrice(q.Price))
	if q.Price.Note != "" {
		fmt.Printf("note:     %s\n", q.Price.Note)
	}
	fmt.Printf("lifetime: %s\n", idle)
	if q.Covered {
		fmt.Println("budget:   the pool covers it")
	} else if q.NotCovered != "" {
		fmt.Printf("budget:   needs your approval, as %s\n", q.NotCovered)
	}
}

func newCloudQuoteCmd() *cobra.Command {
	var f cloudSpecFlags
	cmd := &cobra.Command{
		Use:   "quote [provider]",
		Short: "Show what a cloud node would cost, without creating it",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := f.request(strings.Join(args, ""))
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cloudTimeout, func(ctx context.Context, cl *client.Client) error {
				q, err := cl.CloudQuote(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(q, func() {
					printCloudQuote(q)
					fmt.Printf("\nAccept it with: kaji cloud approve %s %s\n", q.ID, approvalFlag(q.Price))
				})
				return nil
			})
		},
	}
	f.bind(cmd)
	return cmd
}

func approvalFlag(p protocol.CloudPrice) string {
	if !p.Known {
		return "--accept-unknown-price"
	}
	return fmt.Sprintf("--price %q", strconv.FormatFloat(p.Hourly, 'f', -1, 64)+" "+p.Currency)
}

// refuseAgentApproval keeps an agent from accepting a price by itself. It is a guard against eagerness, not a boundary: a program with the user's rights can clear the variable.
func refuseAgentApproval() error {
	if os.Getenv("KAJI_SESSION_ID") != "" {
		return errors.New("a session cannot approve what cloud nodes cost; ask the user to run this command")
	}
	return nil
}

// parseCloudPrice reads an amount per hour with its currency, such as "0.20 USD".
func parseCloudPrice(flag, s string) (float64, string, error) {
	amount, currency, _ := strings.Cut(strings.TrimSpace(s), " ")
	v, err := strconv.ParseFloat(amount, 64)
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if err != nil || !(v >= 0 && v < 1e9) || len(currency) != 3 {
		return 0, "", fmt.Errorf("--%s takes an amount per hour and its currency, such as \"0.20 USD\"", flag)
	}
	return v, currency, nil
}

func printCloudNode(n protocol.CloudNode) {
	cmdutil.PrintOutput(n, func() {
		fmt.Printf("Creating cloud node %s. Follow it with `kaji cloud list`; it takes work once it is ready.\n", n.ID)
	})
}

func newCloudApproveCmd() *cobra.Command {
	var price string
	var unknown bool
	cmd := &cobra.Command{
		Use:   "approve <quote>",
		Short: "Accept the price of a quote and create its node",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseAgentApproval(); err != nil {
				return err
			}
			req := protocol.CloudApproveRequest{QuoteID: args[0], AcceptUnknownPrice: unknown}
			if price != "" {
				var err error
				if req.Hourly, req.Currency, err = parseCloudPrice("price", price); err != nil {
					return err
				}
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				n, err := cl.CloudApprove(ctx, req)
				if err != nil {
					return err
				}
				printCloudNode(n)
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&price, "price", "", "The price you accept, exactly as the quote names it, such as \"0.0832 USD\"")
	cmd.Flags().BoolVar(&unknown, "accept-unknown-price", false, "Accept a quote whose price the provider did not tell")
	cmd.MarkFlagsOneRequired("price", "accept-unknown-price")
	cmd.MarkFlagsMutuallyExclusive("price", "accept-unknown-price")
	return cmd
}

func newCloudCreateCmd() *cobra.Command {
	var f cloudSpecFlags
	var maxHourly string
	var unknown bool
	cmd := &cobra.Command{
		Use:   "create [provider]",
		Short: "Create a cloud node within the pool's budget, or after you accept its price",
		Long: `Create a cloud node within the pool's budget, or after you accept its price.

A node that the approved pool covers is created without a question. For any other the command shows the price and asks. Without a terminal, --max-hourly accepts any price up to a limit.

The node installs the agent CLIs and the toolchains of the repository, gets an EveryAPI key and GitHub access of its own that end with it, and clones the repository. It takes work once at least one agent works there.`,
		Example: "  kaji cloud create --repo git@github.com:acme/app.git\n  kaji cloud create --exclusive --type c7i.xlarge --layers go,node\n  kaji cloud create gcp --type e2-standard-4 --idle 1h --max-hourly \"0.20 USD\"",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := f.request(strings.Join(args, ""))
			if err != nil {
				return err
			}
			var limit float64
			var currency string
			if maxHourly != "" {
				if limit, currency, err = parseCloudPrice("max-hourly", maxHourly); err != nil {
					return err
				}
			}
			var q protocol.CloudQuote
			if err := cmdutil.WithClient(cloudTimeout, func(ctx context.Context, cl *client.Client) error {
				q, err = cl.CloudQuote(ctx, req)
				return err
			}); err != nil {
				return err
			}
			if !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
				printCloudQuote(q)
			}
			create := func(req protocol.CloudApproveRequest) error {
				req.QuoteID = q.ID
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					n, err := cl.CloudApprove(ctx, req)
					if err != nil {
						return err
					}
					printCloudNode(n)
					return nil
				})
			}
			if q.Covered {
				return create(protocol.CloudApproveRequest{WithinBudget: true})
			}
			if err := refuseAgentApproval(); err != nil {
				return err
			}
			interactive := term.IsTerminal(int(os.Stdin.Fd())) && !cmdutil.StructuredOutput()
			if !interactive && maxHourly == "" && !unknown {
				return errors.New("nobody can be asked to accept the price here; pass --max-hourly, or use `kaji cloud quote` and `kaji cloud approve`")
			}
			accepted, err := acceptsCloudPrice(q.Price, maxHourly != "", limit, currency, unknown)
			if err != nil {
				return err
			}
			if !accepted {
				if !interactive {
					return errors.New("the price was not accepted; nothing was created")
				}
				if !cmdutil.Confirm("Create this node for " + formatCloudPrice(q.Price) + "?") {
					return errors.New("nothing was created")
				}
			}
			return create(protocol.CloudApproveRequest{Hourly: q.Price.Hourly, Currency: q.Price.Currency, AcceptUnknownPrice: !q.Price.Known})
		},
	}
	f.bind(cmd)
	cmd.Flags().StringVar(&maxHourly, "max-hourly", "", "Accept a price up to this without asking, such as \"0.20 USD\"")
	cmd.Flags().BoolVar(&unknown, "accept-unknown-price", false, "Accept without asking when the provider does not tell the price")
	return cmd
}

// acceptsCloudPrice reports whether the flags accept a price already. A price above the limit is an error even when someone could be asked, since the limit was the answer.
func acceptsCloudPrice(p protocol.CloudPrice, limited bool, limit float64, currency string, unknown bool) (bool, error) {
	switch {
	case !p.Known:
		return unknown, nil
	case !limited:
		return false, nil
	case p.Currency != currency:
		return false, fmt.Errorf("the price is in %s, but --max-hourly is in %s; nothing was created", p.Currency, currency)
	case p.Hourly > limit:
		return false, fmt.Errorf("the price of %s is above --max-hourly; nothing was created", formatCloudPrice(p))
	}
	return true, nil
}

func newCloudDestroyCmd() *cobra.Command {
	var force, forget bool
	cmd := &cobra.Command{
		Use:   "destroy <node>",
		Short: "Destroy a cloud node with everything on it, or dismiss a failed one",
		Long: `Destroy a cloud node with everything on it, or dismiss a failed one. The sessions that ran on the node go with it.

The command refuses while the node works or holds changes, commits or stashes that exist nowhere else.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cloudTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: args[0], Force: force, Forget: forget}); err != nil {
					return err
				}
				sentence := "Destroying " + args[0] + "; it leaves `kaji cloud list` once its machine is gone"
				if forget {
					sentence = "Forgot " + args[0] + "; check in your cloud account that its machine is gone"
				}
				cmdutil.PrintDone("destroy", args[0], sentence)
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Destroy it even if it works, holds unsaved work or does not answer")
	cmd.Flags().BoolVar(&forget, "forget", false, "Drop a node whose destruction keeps failing; its machine may go on costing money")
	return cmd
}
