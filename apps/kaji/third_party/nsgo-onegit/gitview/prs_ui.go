package gitview

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-onegit/gitview/hosting"
)

// opPRCheckout is the Git write fetching and checking out a pull request branch.
const opPRCheckout = "pr-checkout"

type prsDialog struct {
	open           bool
	loading        bool
	generation     uint64
	remoteName     string
	repo           hosting.RepoRef
	prs            []hosting.PullRequest
	cliUnavailable bool
	err            string

	creating     bool
	creatingBusy bool
	title        string
	body         string
	baseBranch   string
	headBranch   string
	draft        bool
	createErr    string
}

func (v *View) prClient(repo hosting.RepoRef) hosting.Client {
	if v.opts.PRClientFactory != nil {
		return v.opts.PRClientFactory(repo)
	}
	return hosting.NewClient(repo, hosting.HostRunner{Host: v.git.host()})
}

// defaultHostingRemote returns the tracked or default remote name and its
// parsed hosting.RepoRef when hosted on a recognized provider.
func (v *View) defaultHostingRemote() (string, hosting.RepoRef, bool) {
	remote := refRemote(v.repo.github, v.tracking.Upstream)
	if remote == "" {
		remote = (Remotes{Names: slices.Sorted(maps.Keys(v.repo.remoteURLs))}).DefaultRemote()
	}
	url := v.repo.remoteURLs[remote]
	if url == "" {
		return "", hosting.RepoRef{}, false
	}
	repo, ok := hosting.ParseRemoteURL(url)
	if !ok {
		return "", hosting.RepoRef{}, false
	}
	return remote, repo, true
}

// hostingRepoForURL parses rawURL and returns its RepoRef when it belongs to
// a recognized hosting provider (GitHub, GitLab, Bitbucket, Azure DevOps).
func hostingRepoForURL(rawURL string) (hosting.RepoRef, bool) {
	if rawURL == "" {
		return hosting.RepoRef{}, false
	}
	repo, ok := hosting.ParseRemoteURL(rawURL)
	if !ok || !repo.Provider.Valid() || repo.HomeURL() == "" {
		return hosting.RepoRef{}, false
	}
	return repo, true
}

// hostingRepoForRemote returns the recognized hosting.RepoRef for remote.
func (v *View) hostingRepoForRemote(remote string) (hosting.RepoRef, bool) {
	return hostingRepoForURL(v.repo.remoteURLs[remote])
}

// defaultValidHostingRemote returns the default or tracked remote when it
// belongs to a recognized hosting provider.
func (v *View) defaultValidHostingRemote() (string, hosting.RepoRef, bool) {
	remote, repo, ok := v.defaultHostingRemote()
	if !ok || !repo.Provider.Valid() || repo.HomeURL() == "" {
		return "", hosting.RepoRef{}, false
	}
	return remote, repo, true
}

// viewOnProviderLabel returns "View on <Provider>" / "在 <Provider> 上查看".
func (v *View) viewOnProviderLabel(repo hosting.RepoRef) string {
	return v.textf("view_on_provider", map[string]any{"Provider": repo.Provider.DisplayName()})
}

// createPRLabel returns "Create Merge Request…" for GitLab and
// "Create Pull Request…" for other providers.
func (v *View) createPRLabel(repo hosting.RepoRef) string {
	if repo.Provider == hosting.ProviderGitLab {
		return v.text("mr_create_btn")
	}
	return v.text("pr_create_btn")
}

// openPRsDialog opens the Pull Requests dialog and fetches open PRs off-engine.
func (v *View) openPRsDialog() {
	if !v.available() {
		return
	}
	remote, repo, ok := v.defaultHostingRemote()
	if !ok {
		return
	}
	v.openPRsDialogFor(remote, repo, false, "")
}

// openCreatePRDialog opens the Pull Requests dialog directly in creation mode
// for remote and headBranch.
func (v *View) openCreatePRDialog(remote string, repo hosting.RepoRef, headBranch string) {
	if !v.available() {
		return
	}
	v.openPRsDialogFor(remote, repo, true, headBranch)
}

func (v *View) openPRsDialogFor(remote string, repo hosting.RepoRef, creating bool, headBranch string) {
	base := "main"
	if hasRef(v.repo.refTrees.branches, "master") && !hasRef(v.repo.refTrees.branches, "main") {
		base = "master"
	}
	v.prs.open = true
	v.prs.remoteName = remote
	v.prs.repo = repo
	v.prs.creating = creating
	v.prs.headBranch = headBranch
	v.prs.createErr = ""
	if v.prs.baseBranch == "" {
		v.prs.baseBranch = base
	}
	v.reloadPRs()
}

// reloadPRs loads open pull requests off-engine using the hosting client.
func (v *View) reloadPRs() {
	v.prs.generation++
	gen := v.prs.generation
	v.prs.loading = true
	v.prs.cliUnavailable = false
	v.prs.err = ""
	v.invalidate()
	worktree := v.path
	client := v.prClient(v.prs.repo)
	go func() {
		list, err := client.ListPRs(context.Background(), worktree, hosting.ListPRsOptions{State: "open", Limit: 30})
		v.dispatch(func() {
			if gen != v.prs.generation || v.closed {
				return
			}
			v.prs.loading = false
			switch {
			case errors.Is(err, hosting.ErrCLIUnavailable):
				v.prs.cliUnavailable = true
				v.prs.prs = nil
			case err != nil:
				v.prs.err = err.Error()
			default:
				v.prs.prs = list
			}
			v.invalidate()
		})
	}()
}

// checkoutPR fetches the pull request ref into a local pr-<n> branch and checks it out.
func (v *View) checkoutPR(pr hosting.PullRequest) {
	if !v.canSync() {
		return
	}
	refSpec := hosting.PRCheckoutRef(v.prs.repo.Provider, pr.Number)
	remote := v.prs.remoteName
	if refSpec == "" || remote == "" {
		return
	}
	localBranch := fmt.Sprintf("pr-%d", pr.Number)
	v.prs.open = false
	v.run(opPRCheckout, v.text("pr_checkout_failed"), func(git Git, path string) error {
		if err := git.network(path, "fetch", remote, refSpec+":"+localBranch); err != nil {
			return err
		}
		_, err := git.Run(path, "checkout", localBranch)
		return err
	})
}

// prsDialogView lists pull requests with refresh, browser open, checkout, and create flows.
func (v *View) prsDialogView(cx *core.Scope) core.Node {
	d := &v.prs
	submitCreate := func() {
		title := strings.TrimSpace(d.title)
		if title == "" || d.creatingBusy {
			return
		}
		d.creatingBusy = true
		d.createErr = ""
		v.invalidate()
		client := v.prClient(d.repo)
		worktree := v.path
		headBranch := strings.TrimSpace(d.headBranch)
		if headBranch == "" {
			headBranch = v.tracking.Branch
		}
		opts := hosting.CreatePROptions{
			Title:      title,
			Body:       strings.TrimSpace(d.body),
			BaseBranch: strings.TrimSpace(d.baseBranch),
			HeadBranch: headBranch,
			Draft:      d.draft,
		}
		go func() {
			_, err := client.CreatePR(context.Background(), worktree, opts)
			v.dispatch(func() {
				if v.closed {
					return
				}
				d.creatingBusy = false
				if errors.Is(err, hosting.ErrCLIUnavailable) {
					d.createErr = v.text("pr_cli_fallback_opened")
					v.openURL(cx, client.CreatePRURL(opts.BaseBranch, opts.HeadBranch))
					v.invalidate()
					return
				}
				if err != nil {
					d.createErr = err.Error()
					v.invalidate()
					return
				}
				d.creating = false
				d.title, d.body, d.draft, d.createErr = "", "", false, ""
				v.edited()
				v.reloadPRs()
			})
		}()
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 680, height: 500, testID: "prs-dialog",
		title: func() string {
			provider := d.repo.Provider.DisplayName()
			if provider == "" {
				return v.text("prs_title")
			}
			return v.textf("prs_title_provider", map[string]any{"Provider": provider})
		},
		description: func() string { return d.repo.Owner + "/" + d.repo.Name },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{v.dynamic(func(cx *core.Scope) core.Node {
				colors := ui.ColorsOf(cx)
				client := v.prClient(d.repo)
				if d.creating {
					backBtn := ui.Button{Text: v.text("pr_back_to_list"), Variant: ui.ButtonGhost, Size: ui.SizeSmall, TestID: "pr-create-back",
						OnPress: func() { d.creating = false; d.createErr = ""; v.invalidate() }}
					header := row(8, line(v.text("pr_create_title"), 13, ui.Bold, colors.Text), core.Spacer(), backBtn)
					bodyInput := ui.Input{Multiline: true, Label: v.text("pr_body_label"), Placeholder: v.text("pr_body_placeholder"),
						TestID: "pr-create-body", Value: func() string { v.watch(); return d.body },
						OnChange: func(s string) { d.body = s; v.edited() },
						Style:    core.Style{FontSize: 13, Height: core.Pt(110)}}
					var errNode core.Node
					if d.createErr != "" {
						errNode = dialogNote(d.createErr, 12, colors.Warn)
					}
					submitBtn := ui.Button{Text: v.text("pr_create_confirm"), Variant: ui.ButtonPrimary, TestID: "pr-create-submit",
						Disabled: v.is(func() bool { return d.creatingBusy || strings.TrimSpace(d.title) == "" }),
						OnPress:  submitCreate}
					return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 8}), Children: []core.Node{
						header, hairline(cx),
						formField(cx, remoteLabelWidth, v.text("pr_title_label"), nil,
							v.textField(&d.title, v.text("pr_title_label"), v.text("pr_title_placeholder"), true, nil, "pr-create-title")),
						formField(cx, remoteLabelWidth, v.text("pr_base_label"), nil,
							v.textField(&d.baseBranch, v.text("pr_base_label"), "main", false, nil, "pr-create-base")),
						formField(cx, remoteLabelWidth, v.text("pr_body_label"), nil, bodyInput),
						v.formOption(remoteLabelWidth, &d.draft, v.text("pr_draft"), nil),
						errNode,
						row(8, core.Spacer(), submitBtn),
					}}
				}
				var toolbarItems []core.Node
				if !v.opts.ReadOnly {
					toolbarItems = append(toolbarItems, ui.Button{Text: v.text("pr_create_btn"), Icon: lucide.Plus, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, TestID: "pr-create-toggle",
						OnPress: func() { d.creating = true; d.createErr = ""; v.invalidate() }})
				}
				toolbarItems = append(toolbarItems,
					ui.Button{Text: v.text("pr_open_list_web"), Icon: lucide.ExternalLink, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "pr-open-web",
						OnPress: func() { v.openURL(cx, client.ListPRsURL()) }},
					core.Spacer(),
					v.iconButton(v.text("refresh"), lucide.RefreshCw, 26, nil, v.is(func() bool { return d.loading }), v.reloadPRs, "pr-refresh"),
				)
				toolbar := row(6, toolbarItems...)
				if d.loading {
					return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 8}), Children: []core.Node{toolbar, hairline(cx), centered(busyNote(cx, v.text("loading_changes")))}}
				}
				if d.cliUnavailable {
					return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 8}), Children: []core.Node{
						toolbar, hairline(cx),
						centered(column(8,
							muted(cx, v.text("pr_cli_unavailable"), 13),
							ui.Button{Text: v.text("pr_open_list_web"), Icon: lucide.ExternalLink, Variant: ui.ButtonSecondary, TestID: "pr-fallback-open",
								OnPress: func() { v.openURL(cx, client.ListPRsURL()) }},
						)),
					}}
				}
				if d.err != "" {
					return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 8}), Children: []core.Node{toolbar, hairline(cx), centered(dialogNote(d.err, 13, colors.Danger))}}
				}
				var rows []core.Node
				for _, item := range d.prs {
					pr := item
					num := fmt.Sprintf("#%d", pr.Number)
					var badges []core.Node
					if pr.IsDraft || pr.State == hosting.PRStateDraft {
						badges = append(badges, prBadge(cx, v.text("pr_state_draft"), colors.Muted))
					} else {
						badges = append(badges, prBadge(cx, string(pr.State), colors.Up))
					}
					switch pr.ReviewDecision {
					case hosting.ReviewApproved:
						badges = append(badges, prBadge(cx, v.text("pr_review_approved"), colors.Up))
					case hosting.ReviewChangesRequested:
						badges = append(badges, prBadge(cx, v.text("pr_review_changes"), colors.Danger))
					}
					switch pr.ChecksStatus {
					case hosting.ChecksSuccess:
						badges = append(badges, prBadge(cx, v.text("pr_checks_pass"), colors.Up))
					case hosting.ChecksFailure:
						badges = append(badges, prBadge(cx, v.text("pr_checks_fail"), colors.Danger))
					case hosting.ChecksPending:
						badges = append(badges, prBadge(cx, v.text("pr_checks_pending"), colors.Warn))
					}
					titleLine := row(6, append([]core.Node{line(num+" "+pr.Title, 13, ui.Bold, colors.Text)}, badges...)...)
					meta := pr.Author
					if pr.HeadBranch != "" || pr.BaseBranch != "" {
						meta += " · " + pr.HeadBranch + " → " + pr.BaseBranch
					}
					info := column(2, titleLine, line(meta, 11.5, ui.Regular, colors.Muted))
					info.Style.FlexGrow, info.Style.FlexShrink, info.Style.MinWidth = 1, core.Shrink(1), core.Pt(0)
					actions := []core.Node{}
					if !v.opts.ReadOnly && hosting.PRCheckoutRef(d.repo.Provider, pr.Number) != "" {
						actions = append(actions, ui.Button{
							Text: v.text("pr_checkout"), Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
							TestID:   "pr-checkout-" + strconv.Itoa(pr.Number),
							Disabled: v.is(func() bool { return !v.canSync() }),
							OnPress:  func() { v.checkoutPR(pr) },
						})
					}
					if pr.URL != "" {
						actions = append(actions, v.iconButton(v.text("pr_open_browser"), lucide.ExternalLink, 24, nil, nil,
							func() { v.openURL(cx, pr.URL) }, "pr-open-"+strconv.Itoa(pr.Number)))
					}
					card := core.View{
						TestID: "pr-row-" + strconv.Itoa(pr.Number),
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.All(8), CornerRadius: 8, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{BorderColor: colors.Border(), Background: colors.Surface()}
						},
						Children: append([]core.Node{info}, actions...),
					}
					rows = append(rows, card)
				}
				if len(rows) == 0 {
					rows = append(rows, centered(muted(cx, v.text("pr_empty"), 13)))
				}
				return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 8}), Children: []core.Node{
					toolbar, hairline(cx),
					ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 6, Padding: core.Edges{Right: 4}}, Children: rows},
				}}
			})}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{ui.Button{Text: v.text("close_details"), Variant: ui.ButtonPrimary, TestID: "close", OnPress: v.closeDialog(&d.open)}}
		}})
}

func prBadge(cx *core.Scope, label string, colorFn func() core.Color) core.Node {
	t := styledText(label, 10.5, ui.Medium, colorFn)
	t.MaxLines = 1
	return core.View{
		Style: core.Style{Padding: core.Symmetric(1, 6), CornerRadius: 4, BorderWidth: 1, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			c := colorFn()
			return core.Style{BorderColor: ui.Alpha(c, 0.45), Background: ui.Alpha(c, 0.12)}
		},
		Children: []core.Node{t},
	}
}
