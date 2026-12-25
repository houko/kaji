package state

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StudioState belongs to one mounted host. A team continues on the daemon
// when the player opens an employee's conversation or leaves the game.
type StudioState struct {
	lifetime  context.Context
	app       *AppState
	cx        *core.Scope
	Busy      *core.Signal[bool]
	Ready     *core.Signal[bool]
	Staff     *core.Signal[[]protocol.StudioEmployee]
	StaffRead *core.Signal[bool]                   // Staff is what the host answered
	Profile   *core.Signal[protocol.StudioProfile] // the host's company, shared with every view through AppState.StudioCompany
	staffRead uint64
}

func NewStudio(cx *core.Scope, app *AppState) *StudioState { return newStudio(cx, app, false) }

// newStudio is NewStudio, whose Items stay while the host is away when keep is set.
func newStudio(cx *core.Scope, app *AppState, keep bool) *StudioState {
	s := &StudioState{app: app, cx: cx, lifetime: cx.Context(), Busy: core.NewSignal(cx, false), Ready: core.NewSignal(cx, false), Staff: core.NewSignalFunc(cx, []protocol.StudioEmployee(nil), slices.Equal[[]protocol.StudioEmployee]), StaffRead: core.NewSignal(cx, false), Profile: app.StudioCompany.Profile}
	cx.Effect(func() {
		_ = app.ConnGen.Get()
		if app.ConnStatus.Get() == "connected" {
			cx.Untrack(s.Refresh)
		} else if !keep {
			s.Ready.Set(false)
		}
	})
	// Reconcile staff after a team hires, including commissions from another client.
	last := ""
	cx.Effect(func() {
		items := s.Items()
		if len(items) == 0 {
			return
		}
		it := items[0]
		key := it.ID + ":" + it.Studio.Phase + ":" + it.Studio.ActiveID + ":" + strconv.Itoa(len(it.Studio.Hires))
		if last != key {
			last = key
			cx.Untrack(s.refreshStaff)
		}
	})
	return s
}
func (b *BotsState) noteStudio(item protocol.BotItem) {
	current := b.StudioItems.GetUntracked()
	for _, v := range current {
		if v.ID == item.ID && v.UpdatedAt.After(item.UpdatedAt) {
			return
		}
	}
	list := slices.DeleteFunc(slices.Clone(current), func(v protocol.BotItem) bool { return v.ID == item.ID })
	b.StudioItems.Set(append([]protocol.BotItem{item}, list...))
}
func (s *StudioState) Refresh() { s.RefreshThen(func() {}) }

// RefreshThen is Refresh, and runs done once the missions have been read or could not be.
func (s *StudioState) RefreshThen(done func()) {
	b := s.app.Bots
	cl := s.app.Client()
	if cl == nil {
		done()
		return
	}
	b.Refresh()
	s.refreshStaff()
	since := b.writes.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		s.cx.Post(func() {
			defer done()
			if cl != s.app.Client() {
				return
			}
			if err != nil {
				s.app.NotifyError(err.Error())
				return
			}
			list = slices.DeleteFunc(list, func(it protocol.BotItem) bool { return it.Studio == nil })
			b.StudioItems.Set(b.itemsAfter(list, since, func(it protocol.BotItem) bool { return it.Studio != nil }))
			s.Ready.Set(true)
		})
	}()
}

func (s *StudioState) Items() []protocol.BotItem {
	if !s.Ready.Get() {
		return nil
	}
	return s.app.Bots.StudioItems.Get()
}

// LinkProject registers the selected folder without leaving the office or starting a team.
func (s *StudioState) LinkProject(path string, done func(string)) {
	cl := s.app.Client()
	if cl == nil {
		s.app.NotifyError(locales.DaemonNotConnected(s.cx))
		return
	}
	if s.Busy.GetUntracked() || path == "" {
		return
	}
	s.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: path})
		s.cx.Post(func() {
			s.Busy.Set(false)
			if cl != s.app.Client() {
				return
			}
			if err != nil {
				s.app.NotifyError(err.Error())
				return
			}
			s.app.upsertProject(p)
			done(p.ID)
		})
	}()
}

// Dispatch creates a starter bot only when the player explicitly commissions that candidate. Existing employees always use their own provider settings.
func (s *StudioState) Dispatch(order protocol.StudioOrder, starter protocol.BotCreateRequest, done func(protocol.BotItem)) {
	cl := s.app.Client()
	if cl == nil {
		s.app.NotifyError(locales.DaemonNotConnected(s.cx))
		return
	}
	if s.Busy.GetUntracked() || !s.Ready.GetUntracked() {
		return
	}
	s.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var err error
		var item protocol.BotItem
		if order.BotID == "" {
			var b protocol.Bot
			b, err = cl.CreateBot(ctx, starter)
			if err == nil {
				order.BotID = b.ID
			}
		}
		if err == nil {
			item, err = cl.StudioOrder(ctx, order)
		}
		s.cx.Post(func() {
			s.Busy.Set(false)
			if cl != s.app.Client() {
				return
			}
			if err != nil {
				s.app.NotifyError(err.Error())
				s.Refresh()
				return
			}
			s.app.Bots.noteStudio(item)
			s.app.RefreshAll()
			done(item)
		})
	}()
}
func (s *StudioState) Control(item protocol.BotItem, action, check string) {
	s.ControlMission(item, protocol.StudioControl{Action: action, Check: check})
}

func (s *StudioState) ControlMission(item protocol.BotItem, req protocol.StudioControl) {
	s.controlMission(item, req, nil)
}

func (s *StudioState) FundNext(item protocol.BotItem, budget float64, turns int, done func(protocol.BotItem)) {
	s.controlMission(item, protocol.StudioControl{Action: "fund-next", BudgetUSD: budget, MaxTurns: turns}, done)
}

func (s *StudioState) controlMission(item protocol.BotItem, req protocol.StudioControl, done func(protocol.BotItem)) {
	req.ItemID, req.UpdatedAt = item.ID, item.UpdatedAt
	cl := s.app.Client()
	if cl == nil || s.Busy.GetUntracked() {
		return
	}
	s.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		saved, err := cl.StudioControl(ctx, req)
		s.cx.Post(func() {
			s.Busy.Set(false)
			if s.app.Client() != cl {
				return
			}
			if err != nil {
				s.app.NotifyError(err.Error())
				s.Refresh()
				return
			}
			s.app.Bots.noteStudio(saved)
			if done != nil {
				done(saved)
			}
		})
	}()
}

func (s *StudioState) Accept(item protocol.BotItem) {
	if item.Studio == nil || item.Studio.Phase != "review" || item.Status != protocol.BotItemNeedsYou {
		return
	}
	item.Status = protocol.BotItemClosed
	s.app.Bots.UpsertItem(item)
}

// CommandSession sends a direct prompt or live steering instruction to any managed session without leaving Studio.
func (s *StudioState) CommandSession(sessionID, text string, steer bool, done func(bool)) {
	text = strings.TrimSpace(text)
	cl := s.app.Client()
	if cl == nil {
		s.app.NotifyError(locales.DaemonNotConnected(s.cx))
		if done != nil {
			done(false)
		}
		return
	}
	if sessionID == "" || text == "" {
		if done != nil {
			done(false)
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var (
			ag  protocol.SessionSnapshot
			err error
			// The message that follows a steer whose reply was lost is the same one.
			id = newClientMessageID()
		)
		if steer {
			ag, err = cl.SteerSession(ctx, protocol.SteerSessionRequest{SessionID: sessionID, Text: text, ClientMessageID: id})
			if err != nil {
				// Fall back to queued message if live steering is unavailable for the provider or turn already ended.
				ag, err = cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text, Queue: true, ClientMessageID: id})
			}
		} else {
			ag, err = cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text})
		}
		s.cx.Post(func() {
			if cl != s.app.Client() {
				if done != nil {
					done(false)
				}
				return
			}
			if err != nil {
				s.app.NotifyError(err.Error())
				if done != nil {
					done(false)
				}
				return
			}
			s.app.upsertSession(ag)
			if done != nil {
				done(true)
			}
		})
	}()
}

// BroadcastGroup posts a directive to a bot group from the Central Control Room.
func (s *StudioState) BroadcastGroup(groupID, content string, done func(bool)) {
	content = strings.TrimSpace(content)
	cl := s.app.Client()
	if cl == nil || groupID == "" || content == "" {
		if done != nil {
			done(false)
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := cl.SendBotGroupMessage(ctx, protocol.BotGroupSendRequest{GroupID: groupID, Content: content})
		s.cx.Post(func() {
			if cl != s.app.Client() {
				if done != nil {
					done(false)
				}
				return
			}
			if err != nil {
				s.app.NotifyError(err.Error())
				if done != nil {
					done(false)
				}
				return
			}
			if done != nil {
				done(true)
			}
		})
	}()
}

func (s *StudioState) ReadReports(done func([]protocol.StudioReport)) {
	cl := s.app.Client()
	if cl == nil {
		done(nil)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(s.lifetime, 12*time.Second)
		defer cancel()
		reports, err := cl.StudioReports(ctx)
		s.cx.Post(func() {
			if s.app.Client() != cl {
				return
			}
			if err != nil {
				s.app.NotifyError(err.Error())
			}
			done(reports)
		})
	}()
}

func (s *StudioState) refreshStaff() {
	cl := s.app.Client()
	if cl == nil {
		return
	}
	s.staffRead++
	read := s.staffRead
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		people, err := cl.StudioStaff(ctx)
		s.cx.Post(func() {
			if s.app.Client() != cl || read != s.staffRead {
				return
			}
			if err != nil {
				s.app.NotifyError(err.Error())
				return
			}
			s.Staff.Set(people)
			s.StaffRead.Set(true)
		})
	}()
}

func (s *StudioState) Employ(person protocol.StudioEmployee, done func(protocol.StudioEmployee)) {
	cl := s.app.Client()
	if cl == nil || s.Busy.GetUntracked() {
		return
	}
	s.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		employee, err := cl.Employ(ctx, person)
		s.cx.Post(func() {
			s.Busy.Set(false)
			if cl != s.app.Client() {
				return
			}
			s.refreshStaff()
			if err != nil {
				s.app.NotifyError(err.Error())
				return
			}
			staff := slices.DeleteFunc(slices.Clone(s.Staff.GetUntracked()), func(p protocol.StudioEmployee) bool { return p.ID == employee.ID })
			s.Staff.Set(append(staff, employee))
			done(employee)
		})
	}()
}

func (b *BotsState) notifyStudio(item protocol.BotItem) {
	m := item.Studio
	if m.ManagerID == "" || b.app == nil {
		return
	}
	completed := item.Status == protocol.BotItemClosed && m.Stage == protocol.StudioFinanceStage && m.Phase == "review"
	if !completed && item.Status != protocol.BotItemNeedsYou {
		return
	}
	for _, old := range b.StudioItems.GetUntracked() {
		if old.ID == item.ID && (old.Status == item.Status || !old.UpdatedAt.Before(item.UpdatedAt)) {
			return
		}
	}
	s := b.app
	reason := protocol.AttentionPermission
	body := locales.StudioDeskNotice(s.Scope)
	if completed {
		reason = protocol.AttentionFinished
		body = locales.StudioDeskCompletedNotice(s.Scope)
	} else if m.Phase == "stopped" || m.Phase == "queue-error" {
		reason = protocol.AttentionError
	}
	if !s.NotificationPreferences().ShouldDeliver(protocol.NotificationKind{Kind: "session", Reason: reason}) {
		return
	}
	s.NotifyInfo(body)
	if m.Provider == "demo" {
		return
	}
	host := s.ActiveHostID.GetUntracked()
	s.Scope.NotificationPermission(func(p core.NotificationPermission) {
		if p == core.NotificationsGranted && s.ActiveHostID.GetUntracked() == host {
			s.showNotification(core.Notification{ID: "studio:" + item.ID, Title: locales.StudioDeskOperations(s.Scope), Body: body}, nil)
		}
	})
}

func studioRequest[T any](s *StudioState, request func(context.Context, *client.Client) (T, error), done func(T, bool)) {
	cl := s.app.Client()
	if cl == nil {
		var zero T
		done(zero, false)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(s.lifetime, 100*time.Second)
		defer cancel()
		v, err := request(ctx, cl)
		s.cx.Post(func() {
			if s.app.Client() != cl {
				var zero T
				done(zero, false)
				return
			}
			if err != nil {
				s.app.NotifyError(err.Error())
			}
			done(v, err == nil)
		})
	}()
}
func (s *StudioState) ReadOperations(done func(protocol.StudioOperations, bool)) {
	studioRequest(s, func(ctx context.Context, cl *client.Client) (protocol.StudioOperations, error) {
		return cl.StudioOperations(ctx)
	}, done)
}
func (s *StudioState) SaveStudioLimits(v protocol.StudioLimits, done func(protocol.StudioLimits, bool)) {
	studioRequest(s, func(ctx context.Context, cl *client.Client) (protocol.StudioLimits, error) {
		return cl.SetStudioLimits(ctx, v)
	}, done)
}

// CanEditProfile reports whether this client may change the company profile.
func (s *StudioState) CanEditProfile() bool { return s.app.StudioCompany.CanEdit() }

// SaveStudioProfile saves the company profile with the revision it was read at. A refusal shows as an error notice and reads the profile again.
func (s *StudioState) SaveStudioProfile(v protocol.StudioProfile, done func(protocol.StudioProfile, bool)) {
	s.app.StudioCompany.Save(v, func(p protocol.StudioProfile, err error) {
		if err != nil {
			s.app.NotifyError(err.Error())
		}
		done(p, err == nil)
	})
}

func (s *StudioState) Package(it protocol.BotItem, done func(protocol.StudioPackage, bool)) {
	studioRequest(s, func(ctx context.Context, cl *client.Client) (protocol.StudioPackage, error) {
		return cl.StudioPackage(ctx, it)
	}, done)
}

func (s *StudioState) ProjectFindings(project protocol.Project, forge bool, done func([]protocol.StudioFinding, bool)) {
	studioRequest(s, func(ctx context.Context, cl *client.Client) ([]protocol.StudioFinding, error) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		var entries []protocol.StudioFinding
		if forge {
			issues, err := cl.ListForgeIssues(ctx, project.Path, "open", 20)
			if err != nil {
				return nil, err
			}
			for _, v := range issues {
				entries = append(entries, protocol.StudioFinding{Kind: "issue", ProjectID: project.ID, Room: "product", Title: fmt.Sprintf("%s #%d", project.Name, v.Number), Detail: v.Title})
			}
		} else {
			hits, err := cl.SearchFileContents(ctx, protocol.FileContentSearchRequest{Cwd: project.Path, Query: "TODO", CaseSensitive: true, WholeWord: true, Limit: 20})
			if err != nil {
				return nil, err
			}
			for _, v := range hits.Matches {
				line := []rune(strings.TrimSpace(v.Text))
				entries = append(entries, protocol.StudioFinding{Kind: "todo", ProjectID: project.ID, Room: "engineering", Title: fmt.Sprintf("%s · %s:%d", project.Name, v.Path, v.Line), Detail: string(line[:min(len(line), 300)])})
			}
		}
		return entries, nil
	}, done)
}
