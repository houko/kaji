//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func googleEntry(open func()) []core.Node {
	return []core.Node{motion.Action{TestID: "studio-google", Icon: lucide.Cloud, TextFunc: func() string { return "Google" }, Size: ui.SizeSmall, Variant: ui.ButtonOutline, OnPress: open}}
}

func googleProblemCode(cx *core.Scope, code string) string {
	switch code {
	case "", protocol.GoogleWorkErrCanceled:
		return ""
	case protocol.GoogleWorkErrStorage:
		return locales.GoogleWorkStoreError(cx)
	case protocol.GoogleWorkErrClient:
		return locales.GoogleWorkInvalid(cx)
	case protocol.GoogleWorkErrInput:
		return locales.GoogleWorkFields(cx)
	case protocol.GoogleWorkErrChanged:
		return locales.GoogleWorkChanged(cx)
	case protocol.GoogleWorkErrAuth:
		return locales.GoogleWorkAuthError(cx)
	case protocol.GoogleWorkErrForbidden:
		return locales.GoogleWorkForbidden(cx)
	default:
		return locales.GoogleWorkFailed(cx)
	}
}

func googleProblem(cx *core.Scope, err error) string {
	if err == nil || errors.Is(err, context.Canceled) {
		return ""
	}
	var ge *protocol.GoogleWorkError
	if errors.As(err, &ge) {
		return googleProblemCode(cx, ge.Code)
	}
	return locales.GoogleWorkFailed(cx)
}

func googleWorkspace(cx *core.Scope, app *state.AppState, back func()) core.Node {
	ctx := cx.Context()
	refresh := core.NewSignal(cx, 0)
	redraw := func() { refresh.Set(refresh.GetUntracked() + 1) }
	var email string
	var access protocol.GoogleWorkAccess
	var clientID string
	var product protocol.GoogleWorkProduct
	var items []protocol.GoogleWorkItem
	var draft protocol.GoogleWorkDraft
	var status string
	var busy, authorizing, creating, review, forget bool
	var activeFlowID string
	files, mail, events := core.NewSignal(cx, true), core.NewSignal(cx, false), core.NewSignal(cx, false)
	title, to, body := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	start, minutes := core.NewSignal(cx, ""), core.NewSignal(cx, "30")

	clearForm := func() {
		creating, review = false, false
		title.Set("")
		to.Set("")
		body.Set("")
		draft = protocol.GoogleWorkDraft{}
	}

	cancelAuth := func() {
		flowID := activeFlowID
		activeFlowID = ""
		busy, authorizing = false, false
		redraw()
		if flowID != "" && app != nil {
			if cl := app.Client(); cl != nil {
				go func() {
					op, stop := context.WithTimeout(context.Background(), 5*time.Second)
					defer stop()
					_, _ = cl.GoogleWorkConnectCancel(op, flowID)
				}()
			}
		}
	}

	if app != nil {
		unsub := app.SubscribeGoogleWorkConnectDone(func(ev protocol.GoogleWorkConnectDoneEvent) {
			cx.Post(func() {
				if activeFlowID == "" || ev.FlowID != activeFlowID {
					return
				}
				activeFlowID = ""
				busy, authorizing = false, false
				if ev.OK {
					email = ev.Email
					access = ev.Access
					clientID = ""
					status = ""
				} else {
					status = googleProblemCode(cx, ev.ErrorCode)
				}
				redraw()
			})
		})
		cx.Cleanup(func() {
			unsub()
			if activeFlowID != "" {
				flowID := activeFlowID
				activeFlowID = ""
				if cl := app.Client(); cl != nil {
					go func() {
						op, stop := context.WithTimeout(context.Background(), 5*time.Second)
						defer stop()
						_, _ = cl.GoogleWorkConnectCancel(op, flowID)
					}()
				}
			}
		})
	}

	// All state mutations run on the UI thread. Background operations receive immutable input snapshots.
	run := func(work func(context.Context, *client.Client) (func(), error)) {
		if busy {
			return
		}
		if app == nil || app.Client() == nil {
			status = locales.DaemonNotConnected(cx)
			redraw()
			return
		}
		cl := app.Client()
		if !cl.ServerInfo().Features.GoogleWork {
			status = locales.DaemonFeatureUnavailable(cx)
			redraw()
			return
		}
		busy, status = true, ""
		op, cancel := context.WithTimeout(ctx, 35*time.Second)
		redraw()
		go func() {
			done, err := work(op, cl)
			if err == nil && op.Err() != nil {
				err = op.Err()
			}
			cancel()
			cx.Post(func() {
				busy = false
				if app.Client() != cl {
					redraw()
					return
				}
				if err == nil {
					if done != nil {
						done()
					}
				} else {
					status = googleProblem(cx, err)
					review = false
				}
				redraw()
			})
		}()
	}

	var statusSeq uint64
	refreshStatus := func() {
		if app == nil {
			return
		}
		cl := app.Client()
		if cl == nil || !cl.ServerInfo().Features.GoogleWork {
			return
		}
		statusSeq++
		seq := statusSeq
		if !authorizing {
			busy = true
			status = ""
			redraw()
		}
		go func() {
			op, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			st, err := cl.GoogleWorkStatus(op)
			if err == nil && op.Err() != nil {
				err = op.Err()
			}
			cx.Post(func() {
				if seq != statusSeq || app.Client() != cl {
					return
				}
				if !authorizing {
					busy = false
				}
				if err == nil {
					email = st.Email
					access = st.Access
					clientID = st.ClientID
					if email == "" {
						product = ""
						items = nil
						clearForm()
					}
				} else {
					status = googleProblem(cx, err)
				}
				redraw()
			})
		}()
	}
	if app != nil {
		cx.Effect(func() {
			_ = app.ConnGen.Get()
			connected := app.ConnStatus.Get() == "connected"
			supported := app.ServerInfo.Get().Features.GoogleWork
			if !connected {
				return
			}
			if !supported {
				statusSeq++
				if !authorizing {
					busy = false
				}
				email = ""
				access = protocol.GoogleWorkAccess{}
				clientID = ""
				product = ""
				items = nil
				clearForm()
				status = ""
				cx.Untrack(redraw)
				return
			}
			cx.Untrack(refreshStatus)
		})
	} else {
		status = locales.DaemonNotConnected(cx)
	}

	connect := func() {
		if busy {
			return
		}
		reqAccess := protocol.GoogleWorkAccess{Files: files.GetUntracked(), Mail: mail.GetUntracked(), Events: events.GetUntracked()}
		if reqAccess == (protocol.GoogleWorkAccess{}) {
			status = locales.GoogleWorkFields(cx)
			redraw()
			return
		}
		if app == nil || app.Client() == nil {
			status = locales.DaemonNotConnected(cx)
			redraw()
			return
		}
		cl := app.Client()
		if !cl.ServerInfo().Features.GoogleWork {
			status = locales.DaemonFeatureUnavailable(cx)
			redraw()
			return
		}
		busy, authorizing, status = true, true, ""
		redraw()
		go func() {
			op, stop := context.WithTimeout(ctx, 15*time.Second)
			defer stop()
			resp, err := cl.GoogleWorkConnectStart(op, reqAccess)
			cx.Post(func() {
				if err != nil {
					busy, authorizing = false, false
					status = googleProblem(cx, err)
					redraw()
					return
				}
				activeFlowID = resp.FlowID
				cx.OpenURL(resp.AuthURL, func(ok bool) {
					if !ok {
						cancelAuth()
					}
				})
			})
		}()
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
			raw, rerr := io.ReadAll(io.LimitReader(f, 65537))
			_ = f.Close()
			if rerr != nil || len(raw) > 65536 {
				status = locales.GoogleWorkInvalid(cx)
				redraw()
				return
			}
			run(func(op context.Context, cl *client.Client) (func(), error) {
				resp, err := cl.GoogleWorkImportClient(op, raw)
				if err != nil {
					return nil, err
				}
				return func() { clientID = resp.ClientID }, nil
			})
		})
	}

	recent := func(p protocol.GoogleWorkProduct) {
		product = p
		items = nil
		clearForm()
		run(func(op context.Context, cl *client.Client) (func(), error) {
			resp, err := cl.GoogleWorkRecent(op, p)
			if err != nil {
				return nil, err
			}
			return func() { items = resp.Items }, nil
		})
	}

	create := func() {
		p, name := product, title.GetUntracked()
		mailTo, mailBody := strings.TrimSpace(to.GetUntracked()), body.GetUntracked()
		tm, _ := time.ParseInLocation("2006-01-02 15:04", start.GetUntracked(), time.Local)
		duration, _ := strconv.Atoi(minutes.GetUntracked())
		if (p == protocol.GoogleWorkCalendar || p == protocol.GoogleWorkMeet) && (duration < 1 || duration > 1440 || tm.IsZero()) {
			status = locales.GoogleWorkFields(cx)
			redraw()
			return
		}
		run(func(op context.Context, cl *client.Client) (func(), error) {
			if p == protocol.GoogleWorkGmail {
				resp, err := cl.GoogleWorkMailDraft(op, protocol.GoogleWorkMailDraftRequest{To: mailTo, Subject: name, Body: mailBody})
				if err != nil {
					return nil, err
				}
				return func() { clearForm(); draft = resp.Draft; status = locales.GoogleWorkSaved(cx) }, nil
			}
			resp, err := cl.GoogleWorkCreate(op, protocol.GoogleWorkCreateRequest{
				Product:     p,
				Title:       name,
				Start:       tm,
				DurationSec: int64(duration) * 60,
			})
			if err != nil {
				return nil, err
			}
			return func() {
				clearForm()
				items = append([]protocol.GoogleWorkItem{resp.Item}, items...)
				status = locales.GoogleWorkCreated(cx)
			}, nil
		})
	}

	checkMail := func() {
		d := draft
		run(func(op context.Context, cl *client.Client) (func(), error) {
			if _, err := cl.GoogleWorkMailReview(op, d); err != nil {
				return nil, err
			}
			return func() { review = true }, nil
		})
	}

	send := func() {
		if !review || busy {
			return
		}
		d := draft
		review = false
		draft = protocol.GoogleWorkDraft{}
		run(func(op context.Context, cl *client.Client) (func(), error) {
			if _, err := cl.GoogleWorkMailSend(op, d); err != nil {
				return nil, err
			}
			return func() { status = locales.GoogleWorkSent(cx) }, nil
		})
	}

	disconnect := func() {
		run(func(op context.Context, cl *client.Client) (func(), error) {
			if _, err := cl.GoogleWorkDisconnect(op); err != nil {
				return nil, err
			}
			return func() {
				forget = false
				email = ""
				access = protocol.GoogleWorkAccess{}
				clientID = ""
				items = nil
				clearForm()
				status = ""
			}, nil
		})
	}

	return core.Dynamic(func(sc *core.Scope) core.Node {
		_ = refresh.Get()
		white := func() core.Color { return core.RGB(0xfff9ee) }
		gold := func() core.Color { return core.RGB(0xffdc89) }
		muted := func() core.Color { return core.RGB(0xc1d3e8) }
		label := func(t string) core.Node { return theme.Text(t, 13, ui.Regular, muted) }
		heading := func(t string) core.Node { return theme.Text(t, 15, ui.Semibold, white) }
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
		if app != nil && app.ConnStatus.Get() == "connected" && !app.ServerInfo.Get().Features.GoogleWork {
			return stack(
				button("back", locales.BrowserBack(cx), lucide.ArrowLeft, back),
				core.View{TestID: "google-unsupported", Children: []core.Node{label(locales.DaemonFeatureUnavailable(cx))}},
			)
		}
		if busy {
			if authorizing {
				return stack(heading(locales.GoogleWorkPending(cx)), button("stop", locales.ActionCancel(cx), lucide.X, cancelAuth))
			}
			return label(locales.GoogleWorkBusy(cx))
		}
		var nodes []core.Node
		if status != "" {
			nodes = append(nodes, theme.Text(status, 14, ui.Semibold, gold))
		}
		add := func(parts ...core.Node) { nodes = append(nodes, parts...) }
		if email == "" {
			add(button("back", locales.BrowserBack(cx), lucide.ArrowLeft, back))
			toggle := func(id, text, hint string, v *core.Signal[bool]) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Background: core.RGBA(0x43678f, .21), CornerRadius: 12, Padding: core.All(12)}, Children: []core.Node{
					core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 5}, Children: []core.Node{heading(text), label(hint)}},
					motion.Switch{TestID: "google-" + id, Checked: v.Get, OnChange: v.Set, LabelFunc: func() string { return text }},
				}}
			}
			add(toggle("files", locales.GoogleWorkFiles(cx), locales.GoogleWorkFileScope(cx), files), toggle("events", "Calendar · Meet", locales.GoogleWorkEventScope(cx), events), toggle("mail", "Gmail", locales.GoogleWorkMailScope(cx), mail))
			if clientID == "" {
				add(label(locales.GoogleWorkClient(cx)))
			} else {
				add(label(clientID))
			}
			add(button("import", locales.GoogleWorkImport(cx), lucide.FolderOpen, pick))
			if clientID != "" {
				add(button("connect", locales.GoogleWorkConnect(cx), lucide.Cloud, connect))
			}
			return stack(nodes...)
		}
		add(heading(email))
		if forget {
			add(label(locales.GoogleWorkOnly(cx)), row(button("cancel", locales.ActionCancel(cx), lucide.X, cancel), button("forget", locales.ActionConfirm(cx), lucide.LogOut, disconnect)))
		} else if product == "" {
			add(button("back", locales.BrowserBack(cx), lucide.ArrowLeft, back))
			for _, group := range [][]protocol.GoogleWorkProduct{{protocol.GoogleWorkDrive, protocol.GoogleWorkDocs, protocol.GoogleWorkSheets, protocol.GoogleWorkSlides}, {protocol.GoogleWorkCalendar, protocol.GoogleWorkMeet}, {protocol.GoogleWorkGmail}} {
				var buttons []core.Node
				for _, p := range group {
					if access.Allows(p) {
						buttons = append(buttons, button(string(p), string(p), lucide.ChevronRight, func() { recent(p) }))
					}
				}
				if len(buttons) > 0 {
					add(row(buttons...))
				}
			}
			add(button("disconnect", locales.GoogleWorkDisconnect(cx), lucide.LogOut, func() { forget = true; redraw() }), button("grants", locales.GoogleWorkRevoke(cx), lucide.ExternalLink, func() { cx.OpenURL("https://myaccount.google.com/connections", nil) }))
		} else if review {
			add(heading(draft.To), heading(draft.Subject), theme.Text(draft.Body, 14, ui.Regular, white), row(button("cancel", locales.ActionCancel(cx), lucide.X, cancel), button("send", locales.GoogleWorkSend(cx), lucide.Send, send)))
		} else if creating {
			add(heading(string(product)))
			submit := locales.ActionCreate(cx)
			if product == protocol.GoogleWorkGmail {
				add(field("to", locales.GoogleWorkTo(cx), to), field("subject", locales.GoogleWorkSubject(cx), title), field("body", locales.GoogleWorkBody(cx), body))
				submit = locales.GoogleWorkDraft(cx)
			} else {
				add(field("name", locales.GoogleWorkName(cx), title))
				if product == protocol.GoogleWorkMeet || product == protocol.GoogleWorkCalendar {
					add(field("start", locales.GoogleWorkStart(cx)+" · "+time.Now().Format("MST"), start), field("minutes", locales.GoogleWorkDuration(cx), minutes))
					if product == protocol.GoogleWorkMeet {
						add(label(locales.GoogleWorkMeetNote(cx)))
					}
				}
			}
			add(row(button("cancel", locales.ActionCancel(cx), lucide.X, cancel), button("save", submit, lucide.CircleCheck, create)))
		} else {
			newTitle := locales.ActionCreate(cx)
			if product == protocol.GoogleWorkDrive {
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
				if protocol.SafeGoogleLink(item.URL) {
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
