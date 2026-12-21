//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	gw "github.com/yldm-ai/kaji/apps/kaji/internal/googlework"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"google.golang.org/api/googleapi"
)

func googleEntry(open func()) []core.Node {
	return []core.Node{motion.Action{TestID: "studio-google", Icon: lucide.Cloud, TextFunc: func() string { return "Google" }, Size: ui.SizeSmall, Variant: ui.ButtonOutline, OnPress: open}}
}

func googleProblem(cx *core.Scope, err error) string {
	var api *googleapi.Error
	switch {
	case err == nil, errors.Is(err, context.Canceled):
		return ""
	case errors.Is(err, gw.ErrStorage):
		return locales.GoogleWorkStoreError(cx)
	case errors.Is(err, gw.ErrClient):
		return locales.GoogleWorkInvalid(cx)
	case errors.Is(err, gw.ErrInput):
		return locales.GoogleWorkFields(cx)
	case errors.Is(err, gw.ErrChanged):
		return locales.GoogleWorkChanged(cx)
	case errors.Is(err, gw.ErrConsent), errors.As(err, &api) && api.Code == 401:
		return locales.GoogleWorkAuthError(cx)
	case api != nil && api.Code == 403:
		return locales.GoogleWorkForbidden(cx)
	default:
		return locales.GoogleWorkFailed(cx)
	}
}

func googleWorkspace(cx *core.Scope, back func()) core.Node {
	store := cx.Secrets()
	ctx := cx.Context()
	refresh := core.NewSignal(cx, 0)
	redraw := func() { refresh.Set(refresh.GetUntracked() + 1) }
	var account gw.Account
	var client gw.Client
	var product gw.Product
	var items []gw.Item
	var draft gw.Draft
	var status string
	var busy, authorizing, creating, review, forget bool
	var stop context.CancelFunc
	files, mail, events := core.NewSignal(cx, true), core.NewSignal(cx, false), core.NewSignal(cx, false)
	title, to, body := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	start, minutes := core.NewSignal(cx, ""), core.NewSignal(cx, "30")
	clearForm := func() {
		creating, review = false, false
		title.Set("")
		to.Set("")
		body.Set("")
		draft = gw.Draft{}
	}
	// All state mutations run on the UI thread. Background operations receive immutable input snapshots.
	run := func(auth bool, work func(context.Context) (func(), error)) {
		if busy {
			return
		}
		busy, authorizing, status = true, auth, ""
		wait := 35 * time.Second
		if auth {
			wait = 4 * time.Minute
		}
		op, cancel := context.WithTimeout(ctx, wait)
		stop = cancel
		redraw()
		go func() {
			done, err := work(op)
			if err == nil && op.Err() != nil {
				err = op.Err()
			}
			cancel()
			cx.Post(func() {
				busy, authorizing = false, false
				if err == nil {
					done()
				} else {
					status = googleProblem(cx, err)
					review = false
				}
				redraw()
			})
		}()
	}
	load := func() {
		run(false, func(context.Context) (func(), error) {
			a, err := gw.Load(store)
			return func() { account = a }, err
		})
	}
	load()
	request := func(fn func(context.Context, gw.Service) (func(), error)) {
		a := account
		run(false, func(op context.Context) (func(), error) {
			httpClient, err := a.HTTP(op, store)
			if err != nil {
				return nil, err
			}
			done, err := fn(op, gw.Service{Client: httpClient, Access: a.Access, Email: a.Email})
			return func() { account = a; done() }, err
		})
	}
	connect := func() {
		access := gw.Access{Files: files.GetUntracked(), Mail: mail.GetUntracked(), Events: events.GetUntracked()}
		if access == (gw.Access{}) {
			status = locales.GoogleWorkFields(cx)
			redraw()
			return
		}
		c := client
		run(true, func(op context.Context) (func(), error) {
			a, err := c.Connect(op, access, func(link string) {
				cx.Post(func() {
					if op.Err() == nil {
						cx.OpenURL(link, func(ok bool) {
							if !ok {
								stop()
							}
						})
					}
				})
			})
			if err != nil {
				return nil, err
			}
			if err = op.Err(); err != nil {
				return nil, err
			}
			return func() { account = a; client = gw.Client{} }, a.Save(store)
		})
	}
	pick := func() {
		cx.PickFiles(core.PickFilesOptions{Title: locales.GoogleWorkImport(cx), Types: []string{".json"}}, func(chosen []core.File, err error) {
			if err != nil {
				status = locales.GoogleWorkInvalid(cx)
				redraw()
				return
			}
			if len(chosen) != 1 {
				return
			}
			f, e := chosen[0].Open()
			if e != nil {
				status = locales.GoogleWorkInvalid(cx)
				redraw()
				return
			}
			defer f.Close()
			client, e = gw.Import(f)
			status = googleProblem(cx, e)
			redraw()
		})
	}
	recent := func(p gw.Product) {
		product = p
		items = nil
		clearForm()
		request(func(op context.Context, s gw.Service) (func(), error) {
			result, err := s.Recent(op, p)
			return func() { items = result }, err
		})
	}
	create := func() {
		p, name := product, title.GetUntracked()
		d := gw.Draft{To: strings.TrimSpace(to.GetUntracked()), Subject: name, Body: body.GetUntracked()}
		tm, _ := time.ParseInLocation("2006-01-02 15:04", start.GetUntracked(), time.Local)
		duration, _ := strconv.Atoi(minutes.GetUntracked())
		if (p == gw.Calendar || p == gw.Meet) && (duration < 1 || duration > 1440 || tm.IsZero()) {
			status = locales.GoogleWorkFields(cx)
			redraw()
			return
		}
		request(func(op context.Context, s gw.Service) (func(), error) {
			if p == gw.Gmail {
				saved, err := s.Draft(op, d)
				return func() { clearForm(); draft = saved; status = locales.GoogleWorkSaved(cx) }, err
			}
			result, err := s.Create(op, p, name, tm, time.Duration(duration)*time.Minute)
			return func() {
				clearForm()
				items = append([]gw.Item{result}, items...)
				status = locales.GoogleWorkCreated(cx)
			}, err
		})
	}
	checkMail := func() {
		d := draft
		request(func(op context.Context, s gw.Service) (func(), error) {
			return func() { review = true }, s.Review(op, d)
		})
	}
	send := func() {
		if !review || busy {
			return
		}
		d := draft
		review = false
		draft = gw.Draft{}
		request(func(op context.Context, s gw.Service) (func(), error) {
			return func() { status = locales.GoogleWorkSent(cx) }, s.SendConfirmed(op, d)
		})
	}
	return core.Dynamic(func(sc *core.Scope) core.Node {
		_ = refresh.Get()
		white := func() core.Color { return core.RGB(0xfff9ee) }
		gold := func() core.Color { return core.RGB(0xffdc89) }
		muted := func() core.Color { return core.RGB(0xc1d3e8) }
		label := func(t string) core.Node { return ui.Text(t, 13, ui.Regular, muted) }
		heading := func(t string) core.Node { return ui.Text(t, 15, ui.Semibold, white) }
		stack := func(nodes ...core.Node) core.Node { return core.View{Style: core.Style{Gap: 13}, Children: nodes} }
		row := func(nodes ...core.Node) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8}, Children: nodes}
		}
		button := func(id, text string, icon func() *core.SVG, action func()) core.Node {
			return motion.Action{TestID: "google-" + id, TextFunc: func() string { return text }, Icon: icon, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: action}
		}
		field := func(id, text string, v *core.Signal[string]) core.Node {
			return motion.Input{TestID: "google-" + id, LabelFunc: func() string { return text }, Value: v.Get, OnChange: v.Set, Multiline: id == "body"}
		}
		cancel := func() { clearForm(); forget = false; status = ""; redraw() }
		if busy {
			if authorizing {
				return stack(heading(locales.GoogleWorkPending(cx)), button("stop", locales.ActionCancel(cx), lucide.X, stop))
			}
			return label(locales.GoogleWorkBusy(cx))
		}
		var nodes []core.Node
		if status != "" {
			nodes = append(nodes, ui.Text(status, 14, ui.Semibold, gold))
		}
		add := func(parts ...core.Node) { nodes = append(nodes, parts...) }
		if account.Email == "" {
			add(button("back", locales.BrowserBack(cx), lucide.ArrowLeft, back))
			toggle := func(id, text, hint string, v *core.Signal[bool]) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Background: core.RGBA(0x43678f, .21), CornerRadius: 12, Padding: core.All(12)}, Children: []core.Node{
					core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 5}, Children: []core.Node{heading(text), label(hint)}},
					motion.Switch{TestID: "google-" + id, Checked: v.Get, OnChange: v.Set, LabelFunc: func() string { return text }},
				}}
			}
			add(toggle("files", locales.GoogleWorkFiles(cx), locales.GoogleWorkFileScope(cx), files), toggle("events", "Calendar · Meet", locales.GoogleWorkEventScope(cx), events), toggle("mail", "Gmail", locales.GoogleWorkMailScope(cx), mail))
			if client.ID == "" {
				add(label(locales.GoogleWorkClient(cx)))
			} else {
				add(label(client.ID))
			}
			add(button("import", locales.GoogleWorkImport(cx), lucide.FolderOpen, pick))
			if client.ID != "" {
				add(button("connect", locales.GoogleWorkConnect(cx), lucide.Cloud, connect))
			}
			return stack(nodes...)
		}
		add(heading(account.Email))
		if forget {
			add(label(locales.GoogleWorkOnly(cx)), row(button("cancel", locales.ActionCancel(cx), lucide.X, cancel), button("forget", locales.ActionConfirm(cx), lucide.LogOut, func() {
				if store.Delete(gw.Key) != nil {
					status = locales.GoogleWorkStoreError(cx)
				} else {
					forget = false
					account = gw.Account{}
					items = nil
					clearForm()
					status = ""
				}
				redraw()
			})))
		} else if product == "" {
			add(button("back", locales.BrowserBack(cx), lucide.ArrowLeft, back))
			for _, group := range [][]gw.Product{{gw.Drive, gw.Docs, gw.Sheets, gw.Slides}, {gw.Calendar, gw.Meet}, {gw.Gmail}} {
				var buttons []core.Node
				for _, p := range group {
					if account.Access.Allows(p) {
						buttons = append(buttons, button(string(p), string(p), lucide.ChevronRight, func() { recent(p) }))
					}
				}
				if len(buttons) > 0 {
					add(row(buttons...))
				}
			}
			add(button("disconnect", locales.GoogleWorkDisconnect(cx), lucide.LogOut, func() { forget = true; redraw() }), button("grants", locales.GoogleWorkRevoke(cx), lucide.ExternalLink, func() { cx.OpenURL("https://myaccount.google.com/connections", nil) }))
		} else if review {
			add(heading(draft.To), heading(draft.Subject), ui.Text(draft.Body, 14, ui.Regular, white), row(button("cancel", locales.ActionCancel(cx), lucide.X, cancel), button("send", locales.GoogleWorkSend(cx), lucide.Send, send)))
		} else if creating {
			add(heading(string(product)))
			submit := locales.ActionCreate(cx)
			if product == gw.Gmail {
				add(field("to", locales.GoogleWorkTo(cx), to), field("subject", locales.GoogleWorkSubject(cx), title), field("body", locales.GoogleWorkBody(cx), body))
				submit = locales.GoogleWorkDraft(cx)
			} else {
				add(field("name", locales.GoogleWorkName(cx), title))
				if product == gw.Meet || product == gw.Calendar {
					add(field("start", locales.GoogleWorkStart(cx)+" · "+time.Now().Format("MST"), start), field("minutes", locales.GoogleWorkDuration(cx), minutes))
					if product == gw.Meet {
						add(label(locales.GoogleWorkMeetNote(cx)))
					}
				}
			}
			add(row(button("cancel", locales.ActionCancel(cx), lucide.X, cancel), button("save", submit, lucide.CircleCheck, create)))
		} else {
			newTitle := locales.ActionCreate(cx)
			if product == gw.Drive {
				newTitle = locales.GoogleWorkFolder(cx)
			}
			add(row(button("home", string(product), lucide.ArrowLeft, func() { product = ""; status = ""; items = nil; clearForm(); redraw() }), button("reload", locales.ExplorerRefresh(cx), lucide.RefreshCw, func() { recent(product) }), button("new", newTitle, lucide.Plus, func() {
				clearForm()
				creating = true
				start.Set(time.Now().Add(time.Hour).Truncate(time.Minute).Format("2006-01-02 15:04"))
				status = ""
				redraw()
			})))
			if draft.To != "" {
				add(button("review", locales.GoogleWorkReview(cx), lucide.Mail, checkMail))
			}
			if len(items) == 0 && status == "" {
				add(label(locales.GoogleWorkEmpty(cx)))
			}
			for i, item := range items {
				name := item.Title
				if name == "" {
					name = string(product)
				}
				if gw.SafeLink(item.URL) {
					add(button(fmt.Sprint("open-", i), name, lucide.ExternalLink, func() { cx.OpenURL(item.URL, nil) }))
				} else {
					add(heading(name))
				}
				if item.Detail != "" {
					add(label(item.Detail))
				}
			}
		}
		return stack(nodes...)
	})
}
