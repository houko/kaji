package state

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type homeDecisionEntry struct {
	hasCard    bool
	primary    decisionCardRef
	subStart   int
	subEnd     int
	hostID     string
	serverID   string
	remoteHost bool
}

type homeViewScratch struct {
	rankedIdx   map[string]int
	expandedSet map[string]struct{}
	localTree   sessionTreeIndex
	hasLocal    bool
	scopeBuf    []int
	cardRefs    []decisionCardRef
	subRefs     []decisionCardRef
	decisions   []homeDecisionEntry
	keySpans    []int
}

var homeViewScratchPool = sync.Pool{
	New: func() any {
		return &homeViewScratch{
			rankedIdx:   make(map[string]int, 64),
			expandedSet: make(map[string]struct{}, 8),
		}
	},
}

// --- Navigation ---

// Canonical is the section nav shows: the Bots alias reads as Home.
func (n NavSection) Canonical() NavSection {
	if n == NavBots {
		return NavHome
	}
	return n
}

// MigrateActiveNav maps a destination saved by any version to the one it reads as, with what to open there (nil for nothing): Bots is Home; Schedules and Workflows are tabs of Automations; Sessions is the Import Session dialog over the workspace view; Usage is the Usage dialog over whatever shows, which the empty section means; Plugins is a section of Settings; an unknown value is Home.
func MigrateActiveNav(raw string) (NavSection, func(*AppState)) {
	switch nav := NavSection(raw); nav {
	case NavHome, NavBots:
		return NavHome, nil
	case NavWorkspace, NavStudio, NavFleet, NavBotHub, NavProjects, NavAutomations, NavSettings:
		return nav, nil
	case NavPlugins:
		return NavSettings, func(s *AppState) { s.SettingsSection.Set(SettingsPlugins) }
	case NavSchedules:
		return NavAutomations, func(s *AppState) { s.AutomationsTab.Set(AutomationsSchedules) }
	case NavWorkflows:
		return NavAutomations, func(s *AppState) { s.AutomationsTab.Set(AutomationsWorkflows) }
	case NavSessions:
		return NavWorkspace, func(s *AppState) { s.ImportSessionOpen.Set(true) }
	case NavUsage:
		return "", func(s *AppState) { s.UsageOpen.Set(true) }
	}
	return NavHome, nil
}

// LandingNav is where a launch lands given the destination saved at the last one (MigrateActiveNav), with what to open there: Home stands in for the workspace view, as no workspace is selected at launch, and for a destination that keeps what shows.
func LandingNav(saved string) (NavSection, func(*AppState)) {
	nav, open := MigrateActiveNav(saved)
	if nav == "" || nav == NavWorkspace {
		nav = NavHome
	}
	return nav, open
}

// defaultLanguage is the language preference of a client that has picked none: the system's on a phone, which has no wizard to ask in, and Simplified Chinese elsewhere.
func defaultLanguage(cx *core.Scope) string {
	if cx.Env().Idiom() == core.IdiomPhone {
		return ""
	}
	return "zh-Hans"
}

// The dedicated company launcher takes priority over a saved map or dialog.
func (opts BootOptions) landing(saved string) (NavSection, func(*AppState)) {
	if opts.LaunchStudio && opts.LaunchSession == nil {
		return NavStudio, nil
	}
	return LandingNav(saved)
}

// rememberNav saves each destination the user goes to for the next launch (LandingNav).
func (s *AppState) rememberNav(cx *core.Scope) {
	cx.Effect(func() {
		nav := s.ActiveNav.Get().Canonical()
		cx.Untrack(func() {
			if string(nav) != s.NavPref.Get() {
				_ = s.NavPref.Set(string(nav))
			}
		})
	})
}

// rememberNavBeforeSettings keeps the destination the user was on before Settings, for LeaveSettings to go back to.
func (s *AppState) rememberNavBeforeSettings(cx *core.Scope) {
	cx.Effect(func() {
		if nav := s.ActiveNav.Get(); nav != NavSettings {
			s.navBeforeSettings = nav
		}
	})
}

// LeaveSettings goes back from Settings to the destination the user was on before it, Home when there was none.
func (s *AppState) LeaveSettings() {
	nav := s.navBeforeSettings
	if nav == "" || nav == NavSettings {
		nav = NavHome
	}
	s.ActiveNav.Set(nav)
}

// Home already lists tasks. Pinning a second list there is independent of the workspace sidebar and the phone's Spaces tab.
func (s *AppState) DesktopTasksShown() bool {
	return s.SidebarOpen.Get() && (!s.HomeShown() || s.Home.pinTasks.Get())
}

func (s *AppState) ToggleTasks() {
	if !s.CompactLayout.GetUntracked() && core.Untracked(s.Scope, s.HomeShown) {
		open := !core.Untracked(s.Scope, s.DesktopTasksShown)
		_ = s.Home.pinTasks.Set(open)
		if open {
			s.SidebarOpen.Set(true)
		}
		return
	}
	s.SidebarOpen.Update(func(was bool) bool { return !was })
}

// HomeShown reports whether the window shows Home (tracked): Home itself, or the workspace view while no workspace is selected, which Home stands in for.
func (s *AppState) HomeShown() bool {
	switch s.ActiveNav.Get().Canonical() {
	case NavHome:
		return true
	case NavWorkspace:
		return s.SelectedWorkspaceID.Get() == ""
	}
	return false
}

// --- Triage list ---

// Home's sections, keyed as the inbox's where they behave alike under FreezeLayout: Needs you always shows and a row the user snoozes moves at once.
const (
	HomeNeedsYou = "inbox:" + InboxNeedsYou
	HomeFailed   = "home:failed"
	HomeReady    = "home:ready"
	HomeWorking  = "inbox:" + InboxWorking
	HomeSnoozed  = "inbox:" + InboxSnoozed
)

// HomeSectionOrder lists Home's sections in the order they show.
var HomeSectionOrder = []string{HomeNeedsYou, HomeFailed, HomeReady, HomeWorking, HomeSnoozed}

// homeSection places an attention kind in Home: permissions and questions need the user, failures and usage limits failed, unread finishes are ready; read idle workspaces do not show.
func homeSection(k AttentionKind) string {
	switch k {
	case AttentionPermission, AttentionQuestion:
		return HomeNeedsYou
	case AttentionFailed, AttentionUsageLimited:
		return HomeFailed
	case AttentionReady:
		return HomeReady
	case AttentionWorking:
		return HomeWorking
	case AttentionSnoozed:
		return HomeSnoozed
	}
	return ""
}

func homeSectionIndex(k AttentionKind) int {
	switch k {
	case AttentionPermission, AttentionQuestion:
		return 0
	case AttentionFailed, AttentionUsageLimited:
		return 1
	case AttentionReady:
		return 2
	case AttentionWorking:
		return 3
	case AttentionSnoozed:
		return 4
	}
	return -1
}

// HomeSections places a ranking (RankAllWorkspaces) into Home's sections, each in ranking order; archived and read idle workspaces leave Home. A remote host's workspace goes under its RemoteHostKey, so the layout held while the list is frozen tells it from another host's. A section without rows is left out, except Needs you.
func HomeSections(ranked []RankedWorkspace) []SidebarSection {
	return homeSectionsFiltered(ranked, nil)
}

func homeSectionsFiltered(ranked []RankedWorkspace, completed map[string]bool) []SidebarSection {
	var counts [5]int
	total := 0
	for i := range ranked {
		r := &ranked[i]
		if r.Workspace.Archived {
			continue
		}
		if len(completed) > 0 && r.HostID == "" && completed[r.Workspace.ID] {
			continue
		}
		if bi := homeSectionIndex(r.Kind); bi >= 0 {
			counts[bi]++
			total++
		}
	}
	slab := make([]protocol.Workspace, total)
	var buckets [5][]protocol.Workspace
	off := 0
	for bi, c := range counts {
		if c > 0 {
			buckets[bi] = slab[off : off : off+c]
			off += c
		}
	}
	for i := range ranked {
		r := &ranked[i]
		if r.Workspace.Archived {
			continue
		}
		if len(completed) > 0 && r.HostID == "" && completed[r.Workspace.ID] {
			continue
		}
		if bi := homeSectionIndex(r.Kind); bi >= 0 {
			w := r.Workspace
			if r.HostID != "" {
				w.ID = RemoteHostKey(r.HostID, w.ID)
			}
			buckets[bi] = append(buckets[bi], w)
		}
	}
	out := make([]SidebarSection, 0, len(HomeSectionOrder))
	for bi, key := range HomeSectionOrder {
		if key != HomeNeedsYou && len(buckets[bi]) == 0 {
			continue
		}
		out = append(out, SidebarSection{Kind: "home", Key: key, Workspaces: buckets[bi]})
	}
	return out
}

// HomeRow is one row of Home's list: a workspace, with the most urgent card it waits on, or, as a sub-row under it, another of its sessions that waits on the user.
type HomeRow struct {
	// Key identifies the row: the workspace's ID (a remote host's under its RemoteHostKey), or that and the session's for a sub-row.
	Key     string
	Section string
	// HostID is the remote host the workspace belongs to, "" for the active host's; Offline marks a remote host the app cannot reach, whose row answers nothing.
	HostID    string
	Offline   bool
	Workspace protocol.Workspace
	Kind      AttentionKind
	// Session is the session the row speaks for: its card's, else the ranking's top-level session.
	Session protocol.SessionSnapshot
	Card    SlotCard
	HasCard bool
	// Subs are the other sessions' cards, one per session, which expand into sub-rows; Sub marks a sub-row.
	Subs  []SlotCard
	Sub   bool
	Since time.Time
}

// HomeSectionView is one section of Home's list as it shows: its rows (none while collapsed), how many workspaces it holds, how many of them wait behind Show more and, for Snoozed, the earliest wake time.
type HomeSectionView struct {
	Key       string
	Rows      []HomeRow
	Count     int
	More      int
	Collapsed bool
	NextWake  *time.Time
}

// HomeSectionRows is how many workspace rows a section shows before Show more.
const HomeSectionRows = 50

// HomeMoreKey is the toggle key that shows all of section key's rows.
func HomeMoreKey(key string) string { return "more:" + key }

// homeSubKey is the key of session sessionID's sub-row in workspace wsID.
func homeSubKey(wsID, sessionID string) string { return wsID + "/" + sessionID }

// decisionCards are the permission and question cards of workspace wsID and its sessions' trees, most urgent first (slotCards).
func decisionCards(wsID string, sessions []protocol.SessionSnapshot) []SlotCard {
	var out []SlotCard
	for _, c := range slotCards(wsID, "", sessions, nil, "") {
		if c.Kind == SlotPermission || c.Kind == SlotQuestion {
			out = append(out, c)
		}
	}
	return out
}

// Summary is one line on what card c asks.
func (c SlotCard) Summary() string {
	switch c.Kind {
	case SlotPermission:
		p := c.Permission
		return nonEmptyString(p.Title, p.Command, p.FilePath, p.ToolName)
	case SlotQuestion:
		q := c.Question
		first := ""
		if len(q.Questions) > 0 {
			first = q.Questions[0].Question
		}
		plan, _, _ := strings.Cut(strings.TrimSpace(q.PlanText), "\n")
		return nonEmptyString(q.Title, first, plan)
	}
	return ""
}

// ErrorText is a session's LastError as the user reads it: Kaji's own reason in their language, a provider's as it was given.
func ErrorText(cx *core.Scope, lastError string) string {
	if lastError == protocol.TurnCutByExitText {
		return locales.TurnCutByExit(cx)
	}
	return lastError
}

// Summary is what row r says under its title: the question or permission it waits on, else its session's last error, reply or prompt.
func (r HomeRow) Summary(cx *core.Scope) string {
	if r.HasCard {
		return r.Card.Summary()
	}
	if r.Kind == AttentionFailed && r.Session.LastError != "" {
		return ErrorText(cx, r.Session.LastError)
	}
	return nonEmptyString(r.Session.LastAssistantText, r.Session.LastUserText)
}

// WaitSummary is what ranked workspace r waits on the user for, in the one line its row in Home's Needs you says (HomeRow.Summary): its most urgent decision's ask, else its session's last error, reply or prompt.
func WaitSummary(cx *core.Scope, r RankedWorkspace, sessions []protocol.SessionSnapshot) string {
	row := HomeRow{Workspace: r.Workspace, Kind: r.Kind, Session: r.Top}
	if cards := decisionCards(r.Workspace.ID, sessions); len(cards) > 0 {
		row.Card, row.HasCard, row.Session = cards[0], true, cards[0].Session
	}
	return row.Summary(cx)
}

// HomeView lays out Home's sections from the ranking they were placed from (HomeSections), with the active host's sessions and the remote hosts' entries: sections are collapsed when key is a collapsed-by-default section (Working, Snoozed) not in expanded, or any other section in expanded; a section shows its first HomeSectionRows workspaces until its HomeMoreKey is in expanded; a row in expanded shows its sub-rows.
func HomeView(sections []SidebarSection, ranking []RankedWorkspace, sessions []protocol.SessionSnapshot, remote map[string]RemoteHost, expanded []string) []HomeSectionView {
	sc := homeViewScratchPool.Get().(*homeViewScratch)
	defer func() {
		clear(sc.rankedIdx)
		if len(sc.expandedSet) > 0 {
			clear(sc.expandedSet)
		}
		if sc.hasLocal {
			sc.localTree.clearForPool()
			sc.hasLocal = false
		}
		sc.scopeBuf = sc.scopeBuf[:0]
		sc.cardRefs = sc.cardRefs[:0]
		sc.subRefs = sc.subRefs[:0]
		clear(sc.decisions)
		sc.decisions = sc.decisions[:0]
		sc.keySpans = sc.keySpans[:0]
		homeViewScratchPool.Put(sc)
	}()

	rankedIdx := sc.rankedIdx
	for i := range ranking {
		key := ranking[i].Workspace.ID
		if ranking[i].HostID != "" {
			key = RemoteHostKey(ranking[i].HostID, key)
		}
		rankedIdx[key] = i
	}
	var expandedSet map[string]struct{}
	if len(expanded) > 0 {
		expandedSet = sc.expandedSet
		for _, k := range expanded {
			expandedSet[k] = struct{}{}
		}
	}
	var remoteIdx map[string]*sessionTreeIndex
	indexFor := func(hostID string) *sessionTreeIndex {
		if hostID == "" {
			if !sc.hasLocal {
				sc.localTree.reset(sessions)
				sc.hasLocal = true
			}
			return &sc.localTree
		}
		if remoteIdx == nil {
			remoteIdx = make(map[string]*sessionTreeIndex, len(remote))
		}
		if ix, ok := remoteIdx[hostID]; ok {
			return ix
		}
		ix := buildSessionTreeIndex(remote[hostID].Sessions)
		remoteIdx[hostID] = ix
		return ix
	}

	// Pass 1: determine exact visible row counts and collect lightweight decision card refs for HomeNeedsYou.
	out := make([]HomeSectionView, len(sections))
	totalRows := 0
	totalSubs := 0
	totalKeyBytes := 0
	subRefs := sc.subRefs[:0]
	decisions := sc.decisions[:0]
	scopeBuf := sc.scopeBuf[:0]
	cardRefs := sc.cardRefs[:0]
	cardKeyLen := func(ix *sessionTreeIndex, ref decisionCardRef, hostID string) int {
		a := &ix.sessions[ref.sessionIdx]
		n := 0
		if hostID != "" {
			n += len(hostID) + 1
		}
		if ref.kind == SlotPermission {
			return n + len("permission:") + len(a.PendingPermissions[ref.itemIdx].ID)
		}
		return n + len("question:") + len(a.PendingQuestions[ref.itemIdx].ID)
	}

	for si := range sections {
		sec := &sections[si]
		_, toggledSec := expandedSet[sec.Key]
		collapsed := (sec.Key == HomeWorking || sec.Key == HomeSnoozed) != toggledSec
		v := &out[si]
		v.Key = sec.Key
		v.Count = len(sec.Workspaces)
		v.Collapsed = collapsed
		if sec.Key == HomeSnoozed {
			for wi := range sec.Workspaces {
				w := &sec.Workspaces[wi]
				if w.SnoozedUntil != nil && (v.NextWake == nil || w.SnoozedUntil.Before(*v.NextWake)) {
					t := *w.SnoozedUntil
					v.NextWake = &t
				}
			}
		}
		if collapsed {
			continue
		}
		_, all := expandedSet[HomeMoreKey(sec.Key)]
		limit := len(sec.Workspaces)
		if !all && limit > HomeSectionRows {
			v.More = limit - HomeSectionRows
			limit = HomeSectionRows
		}
		totalRows += limit
		if sec.Key != HomeNeedsYou || limit == 0 {
			continue
		}
		for wi := 0; wi < limit; wi++ {
			w := &sec.Workspaces[wi]
			key := w.ID
			wsID := w.ID
			hostID := ""
			serverID := ""
			if rIdx, ok := rankedIdx[key]; ok {
				r := &ranking[rIdx]
				if r.HostID != "" {
					hostID = r.HostID
					serverID = remote[hostID].ServerID
					wsID = r.Workspace.ID
				}
			}
			ix := indexFor(hostID)
			var primary decisionCardRef
			var hasCard bool
			subStart := len(subRefs)
			hasCard, primary, subRefs, scopeBuf, cardRefs = collectHomeRowDecisionRefs(wsID, ix, subRefs, scopeBuf, cardRefs)
			subEnd := len(subRefs)
			decisions = append(decisions, homeDecisionEntry{
				hasCard:  hasCard,
				primary:  primary,
				subStart: subStart,
				subEnd:   subEnd,
				hostID:   hostID,
				serverID: serverID,
			})
			if hasCard {
				totalKeyBytes += cardKeyLen(ix, primary, hostID)
				nSubs := subEnd - subStart
				if nSubs > 0 {
					totalSubs += nSubs
					_, rowExpanded := expandedSet[key]
					if rowExpanded {
						totalRows += nSubs
					}
					for k := subStart; k < subEnd; k++ {
						totalKeyBytes += cardKeyLen(ix, subRefs[k], hostID)
						if rowExpanded {
							totalKeyBytes += len(key) + 1 + len(ix.sessions[subRefs[k].sessionIdx].ID)
						}
					}
				}
			}
		}
	}
	sc.scopeBuf = scopeBuf
	sc.cardRefs = cardRefs
	sc.subRefs = subRefs
	sc.decisions = decisions

	// Pass 2: build all card keys and expanded sub-row keys into one flat string slab.
	var keyB strings.Builder
	if totalKeyBytes > 0 {
		keyB.Grow(totalKeyBytes)
	}
	keySpans := sc.keySpans[:0]
	writeCardKey := func(ix *sessionTreeIndex, ref decisionCardRef, hostID string) {
		start := keyB.Len()
		if hostID != "" {
			keyB.WriteString(hostID)
			keyB.WriteByte(':')
		}
		a := &ix.sessions[ref.sessionIdx]
		if ref.kind == SlotPermission {
			keyB.WriteString("permission:")
			keyB.WriteString(a.PendingPermissions[ref.itemIdx].ID)
		} else {
			keyB.WriteString("question:")
			keyB.WriteString(a.PendingQuestions[ref.itemIdx].ID)
		}
		keySpans = append(keySpans, start, keyB.Len())
	}
	if len(decisions) > 0 {
		decIdx := 0
		for si := range sections {
			sec := &sections[si]
			if out[si].Collapsed || sec.Key != HomeNeedsYou {
				continue
			}
			limit := len(sec.Workspaces) - out[si].More
			for wi := 0; wi < limit; wi++ {
				de := &decisions[decIdx]
				decIdx++
				if !de.hasCard {
					continue
				}
				ix := indexFor(de.hostID)
				writeCardKey(ix, de.primary, de.hostID)
				key := sec.Workspaces[wi].ID
				_, rowExpanded := expandedSet[key]
				for k := de.subStart; k < de.subEnd; k++ {
					writeCardKey(ix, subRefs[k], de.hostID)
					if rowExpanded {
						start := keyB.Len()
						keyB.WriteString(key)
						keyB.WriteByte('/')
						keyB.WriteString(ix.sessions[subRefs[k].sessionIdx].ID)
						keySpans = append(keySpans, start, keyB.Len())
					}
				}
			}
		}
	}
	sc.keySpans = keySpans
	keySlab := keyB.String()
	spanPos := 0
	nextKey := func() string {
		s := keySlab[keySpans[spanPos]:keySpans[spanPos+1]]
		spanPos += 2
		return s
	}

	// Pass 3: materialize all HomeRows and Subs in two flat slabs (zero per-section or per-row slice allocations).
	var rowSlab []HomeRow
	if totalRows > 0 {
		rowSlab = make([]HomeRow, totalRows)
	}
	var subsSlab []SlotCard
	if totalSubs > 0 {
		subsSlab = make([]SlotCard, totalSubs)
	}
	rowPos := 0
	subPos := 0
	decIdx := 0
	fillCard := func(dst *SlotCard, ix *sessionTreeIndex, ref decisionCardRef, hostID, serverID, cardKey string) {
		a := &ix.sessions[ref.sessionIdx]
		if ref.kind == SlotPermission {
			p := &a.PendingPermissions[ref.itemIdx]
			*dst = SlotCard{HostID: hostID, ServerID: serverID, Key: cardKey, Kind: SlotPermission, Session: *a, Permission: *p, Since: p.CreatedAt}
		} else {
			q := &a.PendingQuestions[ref.itemIdx]
			*dst = SlotCard{HostID: hostID, ServerID: serverID, Key: cardKey, Kind: SlotQuestion, Session: *a, Question: *q, Since: q.CreatedAt}
		}
	}

	for si := range sections {
		sec := &sections[si]
		v := &out[si]
		if v.Collapsed {
			continue
		}
		limit := len(sec.Workspaces) - v.More
		if limit == 0 {
			v.Rows = []HomeRow{}
			continue
		}
		secStart := rowPos
		for wi := 0; wi < limit; wi++ {
			w := &sec.Workspaces[wi]
			key := w.ID
			row := &rowSlab[rowPos]
			rowPos++
			row.Key = key
			row.Section = sec.Key
			if rIdx, ok := rankedIdx[key]; ok {
				r := &ranking[rIdx]
				row.Kind = r.Kind
				row.Session = r.Top
				row.Since = r.Since
				if r.HostID != "" {
					h := remote[r.HostID]
					row.HostID = r.HostID
					row.Offline = h.Status == RemoteOffline
					row.Workspace = r.Workspace
				} else {
					row.Workspace = *w
				}
			} else {
				row.Workspace = *w
			}
			if sec.Key == HomeNeedsYou {
				de := &decisions[decIdx]
				decIdx++
				if de.hasCard {
					ix := indexFor(de.hostID)
					fillCard(&row.Card, ix, de.primary, de.hostID, de.serverID, nextKey())
					row.HasCard = true
					row.Session = row.Card.Session
					nSubs := de.subEnd - de.subStart
					if nSubs > 0 {
						sStart := subPos
						_, rowExpanded := expandedSet[key]
						for k := de.subStart; k < de.subEnd; k++ {
							fillCard(&subsSlab[subPos], ix, subRefs[k], de.hostID, de.serverID, nextKey())
							if rowExpanded {
								c := &subsSlab[subPos]
								kind := AttentionPermission
								if c.Kind == SlotQuestion {
									kind = AttentionQuestion
								}
								rowSlab[rowPos] = HomeRow{
									Key:       nextKey(),
									Section:   sec.Key,
									HostID:    row.HostID,
									Offline:   row.Offline,
									Workspace: row.Workspace,
									Kind:      kind,
									Session:   c.Session,
									Card:      *c,
									HasCard:   true,
									Sub:       true,
									Since:     c.Since,
								}
								rowPos++
							}
							subPos++
						}
						row.Subs = subsSlab[sStart:subPos:subPos]
					}
				}
			}
		}
		v.Rows = rowSlab[secStart:rowPos:rowPos]
	}
	return out
}

// FilterHomeSections narrows sections to section filter, there even without rows, and returns the toggled keys that keep it open; an empty filter changes nothing.
func FilterHomeSections(sections []SidebarSection, toggled []string, filter string) ([]SidebarSection, []string) {
	if filter == "" {
		return sections, toggled
	}
	out := []SidebarSection{{Kind: "home", Key: filter}}
	for _, sec := range sections {
		if sec.Key == filter {
			out[0] = sec
		}
	}
	if HomeSectionCollapsed(filter, toggled) {
		if i := slices.Index(toggled, filter); i >= 0 {
			toggled = slices.Delete(slices.Clone(toggled), i, i+1)
		} else {
			toggled = append(slices.Clone(toggled), filter)
		}
	}
	return out, toggled
}

// PhoneHomeSections lays sections out for the compact layout, which has no section to open: every one shows its rows, and finished work comes before failures. toggled is what the user toggled, returned with every section open.
func PhoneHomeSections(sections []SidebarSection, toggled []string) ([]SidebarSection, []string) {
	open := slices.DeleteFunc(slices.Clone(toggled), func(key string) bool { return slices.Contains(HomeSectionOrder, key) })
	open = append(open, HomeWorking, HomeSnoozed)
	out := slices.Clone(sections)
	failed := slices.IndexFunc(out, func(sec SidebarSection) bool { return sec.Key == HomeFailed })
	ready := slices.IndexFunc(out, func(sec SidebarSection) bool { return sec.Key == HomeReady })
	if failed >= 0 && ready > failed {
		sec := out[ready]
		out = slices.Insert(slices.Delete(out, ready, ready+1), failed, sec)
	}
	return out, open
}

// HomeSectionCollapsed reports whether section key is collapsed given the keys the user toggled: Working and Snoozed start collapsed, the others open.
func HomeSectionCollapsed(key string, toggled []string) bool {
	byDefault := key == HomeWorking || key == HomeSnoozed
	return byDefault != slices.Contains(toggled, key)
}

// --- State ---

// HomeState is Home: the dispatch bar that starts tasks in a project, and the triage list of the active host's workspaces that need the user, whose rows answer, finish and snooze in place.
type HomeState struct {
	app *AppState

	dispatches         *core.Persisted[dispatchBook]
	running            *core.Signal[map[string]bool]
	uploading          *core.Signal[map[string]int]
	interaction        uint64
	directoryReady     bool
	pendingNewTaskHost string
	// project is the project picked in the dispatch bar ("" follows the most recently active one); pendingProject the folder of a project to pick once the host lists it.
	project        *core.Signal[string]
	pendingProject *core.Signal[string]
	// Worktree is whether a dispatched task gets its own worktree; it follows the project's last choice until the user flips it.
	Worktree       *core.Signal[bool]
	worktreeChosen bool
	// Automatic lets the daemon choose the host of a task with its own worktree (Placed).
	Automatic *core.Persisted[bool]
	// Count is how many sessions a dispatched task starts: more than one launches an arena of that many lanes.
	Count *core.Signal[int]
	// Config is the new session's provider, model and mode; it follows the create-session preferences until the user picks.
	Config       *core.Signal[protocol.SessionConfig]
	configChosen bool

	// Sections are the list's rows by section (tracked), held in place while the list is frozen.
	Sections *core.Memo[[]HomeSectionView]
	// Rows are the rows j and k walk, in order.
	Rows *core.Memo[[]HomeRow]
	// selected is the key of the selected row; selIndex where it was, so a row that leaves passes the selection to the one after it.
	selected *core.Signal[string]
	selIndex int
	// expanded holds the sections and rows the user toggled from their default (HomeSectionCollapsed, HomeView).
	expanded *core.Signal[[]string]
	// Marked holds the workspaces marked with x, which Done and Snooze act on together.
	Marked *core.Signal[[]string]
	// SnoozeMenu is the workspace whose Snooze menu is open, "" for none.
	SnoozeMenu *core.Signal[string]
	// Filter is the HomeFilter: the one section the list shows, open, as Fleet's counters lead to it ("" shows them all). Leaving Home clears it.
	Filter *core.Signal[string]
	// HostFilter is the one host whose workspaces Home's list shows: "" for all hosts, the active host's ID for it alone, a remote host's for that one. A host that is gone counts as all.
	HostFilter *core.Persisted[string]
	pinTasks   *core.Persisted[bool]
	// workStarts is when the work of every host's workspaces began, by which ranking and the sidebar order those at work (tracked).
	workStarts *core.Memo[map[string]workStart]
	// ranking is the ranking of every host's workspaces (tracked).
	ranking *core.Memo[[]RankedWorkspace]
	// shown is the part of ranking on the hosts HostFilter keeps (tracked).
	shown *core.Memo[[]RankedWorkspace]

	// FocusDispatch, FocusList and FocusReply ask the dispatch bar, the list and the detail pane's reply box to take the keyboard focus; the view lowers them.
	FocusDispatch *core.Signal[bool]
	FocusList     *core.Signal[bool]
	FocusReply    *core.Signal[bool]
	// DetailShown is whether the window is wide enough for the detail pane, whose reply box list.reply focuses; the view sets it.
	DetailShown *core.Signal[bool]
	// ReplyDrafts are what the reply box holds for each session.
	ReplyDrafts map[string]string

	// frozen is the layout held while a FreezeReason is on (Freeze), nil otherwise.
	frozen *core.Signal[[]SidebarSection]
	held   FreezeReason
}

func newHomeState(cx *core.Scope, s *AppState) *HomeState {
	h := &HomeState{
		app:            s,
		dispatches:     core.NewPersisted(cx, "kaji.home.dispatch", dispatchBook{}, core.PersistOptions{}),
		uploading:      core.NewSignalFunc(cx, map[string]int{}, nil),
		running:        core.NewSignalFunc(cx, map[string]bool{}, nil),
		project:        core.NewSignal(cx, ""),
		pendingProject: core.NewSignal(cx, ""),
		Worktree:       core.NewSignal(cx, false),
		Automatic:      core.NewPersisted(cx, "kaji.home.automatic-host", true, core.PersistOptions{}),
		Count:          core.NewSignal(cx, 1),
		Config:         core.NewSignalFunc(cx, protocol.SessionConfig{}, nil),
		selected:       core.NewSignal(cx, ""),
		expanded:       core.NewSignalFunc(cx, []string(nil), nil),
		Marked:         core.NewSignalFunc(cx, []string(nil), nil),
		SnoozeMenu:     core.NewSignal(cx, ""),
		Filter:         core.NewSignal(cx, ""),
		HostFilter:     core.NewPersisted(cx, "kaji.home.hostFilter", "", core.PersistOptions{}),
		pinTasks:       core.NewPersisted(cx, "kaji.home.pinTasks", false, core.PersistOptions{}),
		FocusDispatch:  core.NewSignal(cx, false),
		FocusList:      core.NewSignal(cx, false),
		FocusReply:     core.NewSignal(cx, false),
		DetailShown:    core.NewSignal(cx, false),
		ReplyDrafts:    map[string]string{},
		frozen:         core.NewSignalFunc(cx, []SidebarSection(nil), nil),
	}
	lastHost := s.ActiveHostID.GetUntracked()
	cx.Effect(func() {
		host := s.ActiveHostID.Get()
		shown := s.HomeShown()
		cx.Untrack(func() {
			if !shown {
				h.pendingNewTaskHost = ""
				h.interaction++
			}
			if host != lastHost {
				h.pendingNewTaskHost = ""
				lastHost = host
				h.pendingProject.Set("")
				h.SetProject("")
			}
		})
	})
	var starts map[string]workStart
	h.workStarts = core.NewMemoFunc(cx, func() map[string]workStart {
		starts = workStarts(starts, s.Sessions.Get(), s.RemoteHosts())
		return starts
	}, maps.Equal[map[string]workStart])
	h.ranking = core.NewMemoFunc(cx, func() []RankedWorkspace {
		return rankAllWorkspaces(true, s.Workspaces.Get(), s.Sessions.Get(), s.RemoteHosts(), h.workStarts.Get(), time.Now())
	}, nil)
	h.shown = core.NewMemoFunc(cx, func() []RankedWorkspace {
		all := h.ranking.Get()
		local, hosts := ScopeHosts(h.HostFilter.Get(), s.ActiveHostID.Get(), s.RemoteHosts())
		if local && len(hosts) == len(s.RemoteHosts()) {
			return all
		}
		return slices.DeleteFunc(slices.Clone(all), func(r RankedWorkspace) bool {
			if r.HostID == "" {
				return !local
			}
			return !slices.ContainsFunc(hosts, func(rh RemoteHost) bool { return rh.ID == r.HostID })
		})
	}, nil)
	h.Sections = core.NewMemoFunc(cx, func() []HomeSectionView {
		sections, expanded := FilterHomeSections(h.sections(), h.expanded.Get(), h.Filter.Get())
		if s.CompactLayout.Get() {
			sections, expanded = PhoneHomeSections(sections, expanded)
		}
		view := HomeView(sections, h.shown.Get(), s.Sessions.Get(), s.RemoteSessions.Get(), expanded)
		host := s.ActiveHostID.Get()
		for _, sec := range view {
			for i := range sec.Rows {
				sec.Rows[i].Card.Origin = host
			}
		}
		return view
	}, nil)
	cx.Effect(func() {
		if !s.HomeShown() {
			cx.Untrack(func() { h.Filter.Set("") })
		}
	})
	h.Rows = core.NewMemoFunc(cx, func() []HomeRow {
		var out []HomeRow
		for _, sec := range h.Sections.Get() {
			out = append(out, sec.Rows...)
		}
		return out
	}, nil)
	// The new session follows the create-session preferences, and the worktree switch the project's last choice, until the user picks otherwise.
	cx.Effect(func() {
		s.Providers.Get()
		s.Chat.Preferences.Get()
		cx.Untrack(func() {
			if !h.configChosen {
				h.Config.Set(s.NewSessionConfig(s.DefaultNewSessionProvider()))
			}
		})
	})
	cx.Effect(func() {
		path := h.pendingProject.Get()
		if path == "" {
			return
		}
		for _, p := range s.Projects.Get() {
			if filepath.Clean(p.Path) == path {
				cx.Untrack(func() {
					h.pendingProject.Set("")
					h.SetProject(p.ID)
				})
				return
			}
		}
	})
	cx.Effect(func() {
		p := h.Project()
		s.Chat.Preferences.Get()
		cx.Untrack(func() {
			if !h.worktreeChosen && p != nil {
				h.Worktree.Set(s.ProjectWorktreePreference(p.Path))
			}
		})
	})
	return h
}

// Show opens Home; with dispatch its dispatch bar takes the keyboard focus (workspace.new). Before the first project or workspace Home has no dispatch bar, so dispatch opens the new workspace dialog that Home's Add project opens.
func (h *HomeState) Show(dispatch bool) {
	h.app.ActiveNav.Set(NavHome)
	h.pendingNewTaskHost = ""
	if !dispatch {
		return
	}
	if len(h.app.Projects.GetUntracked()) == 0 && len(h.app.Workspaces.GetUntracked()) == 0 {
		if !h.directoryReady {
			h.pendingNewTaskHost = h.app.ActiveHostID.GetUntracked()
			return
		}
		h.app.NewWorkspaceOpen.Set(true)
		return
	}
	h.FocusDispatch.Set(true)
}

// An empty startup cache says nothing about the connected host. Resolve the request once both lists arrive.
func (h *HomeState) directoryLoaded() {
	h.directoryReady = true
	host := h.pendingNewTaskHost
	h.pendingNewTaskHost = ""
	if host != "" && host == h.app.ActiveHostID.GetUntracked() && h.app.HomeShown() && !h.app.NewWorkspaceOpen.GetUntracked() {
		h.Show(true)
	}
}

// ShowFiltered opens Home on section key alone (Filter).
func (h *HomeState) ShowFiltered(key string) {
	h.app.ActiveNav.Set(NavHome)
	h.Filter.Set(key)
}

// sections is the list's sections (tracked): fresh, or held in place while the list is frozen.
func (h *HomeState) sections() []SidebarSection {
	fresh := h.freshSections()
	if frozen := h.frozen.Get(); frozen != nil {
		return FreezeLayout(fresh, frozen)
	}
	return fresh
}

func (h *HomeState) freshSections() []SidebarSection {
	ranked := h.shown.Get()
	var completed map[string]bool
	if h.app.Shell != nil {
		completed = h.app.Shell.completedWorkspaces()
	}
	return homeSectionsFiltered(ranked, completed)
}

// ScopeHosts narrows the hosts Home's list takes to host filter filter (HomeState.HostFilter): whether it takes the active host active, and which remote hosts. An empty filter, or one that names no host, takes them all.
func ScopeHosts(filter, active string, remote []RemoteHost) (local bool, hosts []RemoteHost) {
	switch {
	case filter == "":
		return true, remote
	case filter == active:
		return true, nil
	}
	for _, rh := range remote {
		if rh.ID == filter {
			return false, []RemoteHost{rh}
		}
	}
	return true, remote
}

// HostScope is the host filter in force (tracked): HostFilter while it names the active host or a remote one, else "" for all hosts.
func (h *HomeState) HostScope() string {
	f := h.HostFilter.Get()
	if f == "" || f == h.app.ActiveHostID.Get() {
		return f
	}
	if _, hosts := ScopeHosts(f, h.app.ActiveHostID.Get(), h.app.RemoteHosts()); len(hosts) == 1 && hosts[0].ID == f {
		return f
	}
	return ""
}

// Waiting are the workspaces of every host that wait on the user to act (tracked), whatever host Home's list is narrowed to, most urgent first: those up to a usage limit, as BadgeCount counts them, on a host the app reaches. The command center's Needs you lists them, and the Dock badge, the sidebar's Home row and the phone's Home tab count them.
func (h *HomeState) Waiting() []RankedWorkspace {
	remote := h.app.RemoteSessions.Get()
	var out []RankedWorkspace
	for _, r := range h.ranking.Get() {
		if r.Kind > AttentionUsageLimited {
			break
		}
		if r.HostID != "" && remote[r.HostID].Status == RemoteOffline {
			continue
		}
		out = append(out, r)
	}
	return out
}

// waitingCount computes len(h.Waiting()) directly without allocating or sorting RankedWorkspace slices, so badge updates never force full Home ranking recomputation when Home is not shown.
func (h *HomeState) waitingCount() int {
	now := time.Now()
	n := h.app.badgeWS.countBadge(h.app.Workspaces.Get(), h.app.Sessions.Get(), now, &h.app.lastSessionUpsert)
	for _, rh := range h.app.RemoteHosts() {
		if rh.Status == RemoteOffline {
			continue
		}
		n += BadgeCount(rh.Workspaces, rh.Sessions, now)
	}
	return n
}

// WaitingCount returns the number of workspaces waiting on the user across reachable hosts without materializing or sorting RankedWorkspace slices (tracked).
func (h *HomeState) WaitingCount() int { return h.waitingCount() }

// HasWaiting reports whether at least one workspace on any reachable host waits on the user (tracked).
func (h *HomeState) HasWaiting() bool { return h.waitingCount() > 0 }

// HostWaits is the most urgent kind of the workspaces that wait on the user on host id, the active host's or another's ID, and whether there is one (tracked).
func (h *HomeState) HostWaits(id string) (AttentionKind, bool) {
	if id == h.app.ActiveHostID.Get() {
		id = ""
	}
	for _, r := range h.Waiting() {
		if r.HostID == id {
			return r.Kind, true
		}
	}
	return AttentionIdle, false
}

// HostSessions are the sessions of host hostID (tracked): the active host's for "", else the remote host's.
func (s *AppState) HostSessions(hostID string) []protocol.SessionSnapshot {
	if hostID == "" {
		return s.Sessions.Get()
	}
	return s.RemoteSessions.Get()[hostID].Sessions
}

// Freeze turns reason on or off, as the sidebar's freeze does: the first reason on holds the list's layout, so rows do not move under the pointer or the keyboard; the last one off lets it go and has the screen reader say how many rows came in meanwhile.
func (h *HomeState) Freeze(reason FreezeReason, on bool) {
	was := h.held
	h.held &^= reason
	if on {
		h.held |= reason
	}
	cx := h.app.Scope
	switch {
	case was == 0 && h.held != 0:
		h.frozen.Set(core.Untracked(cx, h.freshSections))
	case was != 0 && h.held == 0:
		if n := core.Untracked(cx, h.PendingWhileFrozen); n > 0 {
			cx.Announce(locales.HomeNewWhileFrozen(cx, n))
		}
		h.frozen.Set(nil)
	}
}

// PendingWhileFrozen is how many rows the frozen list holds back (tracked).
func (h *HomeState) PendingWhileFrozen() int {
	frozen := h.frozen.Get()
	if frozen == nil {
		return 0
	}
	fresh := h.freshSections()
	return PendingWhileFrozen(fresh, FreezeLayout(fresh, frozen))
}

// Toggle opens or collapses section or row key.
func (h *HomeState) Toggle(key string) {
	h.expanded.Update(func(cur []string) []string {
		if i := slices.Index(cur, key); i >= 0 {
			return slices.Delete(slices.Clone(cur), i, i+1)
		}
		return append(slices.Clone(cur), key)
	})
}

// Expanded reports whether row key shows its sub-rows (tracked).
func (h *HomeState) Expanded(key string) bool { return slices.Contains(h.expanded.Get(), key) }

// Selected returns the selected row (tracked): the row with the selected key, or once that row left the list the row now where it was, or false for an empty list.
func (h *HomeState) Selected() (HomeRow, bool) {
	rows := h.Rows.Get()
	if len(rows) == 0 {
		return HomeRow{}, false
	}
	key := h.selected.Get()
	for _, r := range rows {
		if r.Key == key {
			return r, true
		}
	}
	return rows[min(h.selIndex, len(rows)-1)], true
}

func (h *HomeState) selectedUntracked() (r HomeRow, ok bool) {
	h.app.Scope.Untrack(func() { r, ok = h.Selected() })
	return r, ok
}

// IsSelected reports whether row key is the selected row (tracked).
func (h *HomeState) IsSelected(key string) bool {
	r, ok := h.Selected()
	return ok && r.Key == key
}

// Inspecting reports an explicit choice. The fallback cursor for keyboard shortcuts must not open the first task on arrival.
func (h *HomeState) Inspecting() bool {
	r, ok := h.Selected()
	return ok && r.Key == h.selected.Get()
}

// Select selects row key.
func (h *HomeState) Select(key string) {
	for i, r := range h.Rows.GetUntracked() {
		if r.Key == key {
			h.selIndex = i
		}
	}
	h.selected.Set(key)
}

// Move selects the row delta places away, and reports whether there was one.
func (h *HomeState) Move(delta int) bool {
	rows := h.Rows.GetUntracked()
	cur, ok := h.selectedUntracked()
	if !ok {
		return false
	}
	i := slices.IndexFunc(rows, func(r HomeRow) bool { return r.Key == cur.Key }) + delta
	if i < 0 || i >= len(rows) {
		return false
	}
	h.Select(rows[i].Key)
	return true
}

// Open opens the selected row where it waits (OpenAttention), a sub-row on its session.
func (h *HomeState) Open() bool {
	r, ok := h.selectedUntracked()
	if !ok {
		return false
	}
	h.OpenRow(r)
	return true
}

// OpenRow opens row r: a sub-row on its session, a workspace row where it waits; a remote host's row switches to that host first, and an offline host's row opens nothing.
func (h *HomeState) OpenRow(r HomeRow) {
	if r.HostID != "" {
		if !r.Offline {
			h.app.OpenRemoteAttention(r.HostID, r.Workspace.ID)
		}
		return
	}
	if r.Sub {
		if h.app.OpenSession(r.Session.ID) {
			h.app.Shell.FocusAttentionSlot.Set(true)
		}
		return
	}
	h.app.OpenAttention(r.Workspace.ID)
}

// Approve allows the selected row's permission, for the rest of the session when always, or sends its question's answer or approves its plan, without opening the workspace; a remote host's session hears it through that host (routeToRemote).
func (h *HomeState) Approve(always bool) bool {
	r, ok := h.selectedUntracked()
	return ok && r.Answers() && h.app.ApproveCard(r.Card, always)
}

// Deny denies the selected row's permission or sends its plan back.
func (h *HomeState) Deny() bool {
	r, ok := h.selectedUntracked()
	return ok && r.Answers() && h.app.DenyCard(r.Card)
}

// Option picks option n of the selected row's question.
func (h *HomeState) Option(n int) bool {
	r, ok := h.selectedUntracked()
	return ok && r.Answers() && h.app.PickCardOption(r.Card, n)
}

// Answers reports whether row r answers in place: it waits on a card, on a host the app reaches.
func (r HomeRow) Answers() bool { return r.HasCard && !r.Offline }

// targets are the workspaces Done and Snooze act on: the marked ones when the selected row is among them, else the selected row's. A remote host's workspace is finished and snoozed on that host, once opened there.
func (h *HomeState) targets() []string {
	r, ok := h.selectedUntracked()
	if !ok || r.HostID != "" {
		return nil
	}
	if marked := h.Marked.GetUntracked(); slices.Contains(marked, r.Workspace.ID) {
		return marked
	}
	return []string{r.Workspace.ID}
}

// Done finishes the selected workspace, or the marked ones (ShellUIState.DoneWorkspace): mod+z takes it back while its toast shows.
func (h *HomeState) Done() bool {
	ids := h.targets()
	if len(ids) == 0 {
		return false
	}
	h.DoneWorkspaces(ids)
	return true
}

// DoneWorkspaces is Done on the workspaces (ShellUIState.DoneWorkspaces), which leaves none marked.
func (h *HomeState) DoneWorkspaces(ids []string) {
	h.Marked.Set(nil)
	h.app.Shell.DoneWorkspaces(ids)
}

// Snooze opens the selected row's Snooze menu.
func (h *HomeState) Snooze() bool {
	r, ok := h.selectedUntracked()
	if !ok || r.HostID != "" {
		return false
	}
	h.SnoozeMenu.Set(r.Workspace.ID)
	return true
}

// SnoozeTargets are the workspaces a snooze chosen in workspace wsID's menu applies to: the marked ones when wsID is among them.
func (h *HomeState) SnoozeTargets(wsID string) []string {
	if marked := h.Marked.GetUntracked(); slices.Contains(marked, wsID) {
		return marked
	}
	return []string{wsID}
}

// Unread marks the selected workspace unread.
func (h *HomeState) Unread() bool {
	r, ok := h.selectedUntracked()
	if !ok || r.HostID != "" {
		return false
	}
	h.app.MarkWorkspaceUnread(r.Workspace.ID)
	return true
}

// ToggleMark marks or unmarks the selected workspace for Done and Snooze.
func (h *HomeState) ToggleMark() bool {
	r, ok := h.selectedUntracked()
	if !ok || r.HostID != "" {
		return false
	}
	h.Marked.Update(func(cur []string) []string {
		if i := slices.Index(cur, r.Workspace.ID); i >= 0 {
			return slices.Delete(slices.Clone(cur), i, i+1)
		}
		return append(slices.Clone(cur), r.Workspace.ID)
	})
	return true
}

// IsMarked reports whether workspace wsID is marked (tracked).
func (h *HomeState) IsMarked(wsID string) bool { return slices.Contains(h.Marked.Get(), wsID) }

// Reply answers the selected row: text sent while it waits on a permission denies it with text as the reason, else text goes to the row's session as a message. A remote host's row takes only the denial (RepliesTo).
func (h *HomeState) Reply(text string) bool {
	app := h.app
	text = strings.TrimSpace(text)
	r, ok := h.selectedUntracked()
	if !ok || text == "" || r.Session.ID == "" || !r.RepliesTo() {
		return false
	}
	if r.HasCard && r.Card.Kind == SlotPermission {
		return app.DecidePermission(r.Card, protocol.PermissionDeny, text)
	}
	sessionID := r.Session.ID
	go app.sendSessionMessage(sessionID, text, nil, newClientMessageID(), func(err error) {
		app.Scope.Post(func() {
			app.NotifyError(err.Error())
			app.keepUnsent(UnsentFromHome(sessionID), Unsent{Text: text})
		})
	})
	return true
}

// RepliesTo reports whether the detail pane's reply box answers row r: any row of the active host, and a remote host's permission the app can reach, which the reply denies.
func (r HomeRow) RepliesTo() bool {
	return r.HostID == "" || (r.Answers() && r.Card.Kind == SlotPermission)
}

// Offers reports whether list action id (shortcuts_list.go) applies to Home's list now (tracked): an action Home's list binds, while Home shows a row, and for the answering verbs while the row's card takes them. A remote host's row answers in place and opens, while that host is reachable; the rest of its workspace's actions wait until it is opened there.
func (h *HomeState) Offers(id string) bool {
	if a, ok := ShortcutActionByID(id); !ok || a.Lists&ListHome == 0 || !h.app.HomeShown() {
		return false
	}
	r, ok := h.Selected()
	if !ok {
		return false
	}
	switch id {
	case "list.approve", "list.approve_always", "list.deny":
		return r.Answers() && h.app.CardOffers(r.Card, strings.TrimPrefix(id, "list."))
	case "list.dispatch", "list.down", "list.up":
		return true
	case "list.reply":
		return h.DetailShown.Get() && r.RepliesTo()
	case "list.open":
		return !r.Offline
	}
	if n, isOption := strings.CutPrefix(id, "list.option."); isOption {
		return r.Answers() && h.app.CardOffers(r.Card, "option."+n)
	}
	return r.HostID == ""
}

// --- Dispatch bar ---

// Project returns the current or last saved selection on this host, falling
// back to the most recently active project and then the first project.
func (h *HomeState) Project() *protocol.Project {
	projects := h.app.Projects.Get()
	if len(projects) == 0 {
		return nil
	}
	id := h.project.Get()
	if id == "" {
		id = h.dispatches.Get().Selected[h.app.ActiveHostID.Get()]
	}
	if id != "" {
		for i := range projects {
			if projects[i].ID == id {
				return &projects[i]
			}
		}
	}
	workspaces := h.app.Workspaces.Get()
	latestIdx := -1
	for i := range workspaces {
		w := &workspaces[i]
		if !w.Archived && w.ProjectID != "" && (latestIdx < 0 || w.UpdatedAt.After(workspaces[latestIdx].UpdatedAt)) {
			latestIdx = i
		}
	}
	if latestIdx >= 0 {
		pid := workspaces[latestIdx].ProjectID
		for i := range projects {
			if projects[i].ID == pid {
				return &projects[i]
			}
		}
	}
	return &projects[0]
}

// SetProject picks the project the dispatch bar starts tasks in.
func (h *HomeState) SetProject(id string) {
	h.interaction++
	h.project.Set(id)
	if id != "" {
		h.carryUnassigned(false)
		host := h.app.ActiveHostID.GetUntracked()
		if book := h.dispatches.GetUntracked(); book.Selected[host] != id {
			b := book.copy()
			b.Selected[host] = id
			h.save(b)
		}
	}
	h.worktreeChosen = false
	if p := core.Untracked(h.app.Scope, h.Project); p != nil {
		h.Worktree.Set(h.app.ProjectWorktreePreference(p.Path))
	}
}

// PickProject picks the project at path once the host lists it, as onboarding does for the project it just added.
func (h *HomeState) PickProject(path string) {
	h.pendingProject.Set(filepath.Clean(path))
}

// SetWorktree turns the dispatched task's worktree on or off.
func (h *HomeState) SetWorktree(on bool) {
	h.worktreeChosen = true
	h.Worktree.Set(on)
}

// CanPlace reports whether the active daemon can choose between several hosts (tracked).
func (h *HomeState) CanPlace() bool {
	if !h.app.ServerInfo.Get().Features.Placement {
		return false
	}
	p := h.Project()
	return p != nil && p.IsGitRepo && slices.ContainsFunc(h.app.HubHosts.Get(), func(c protocol.ConnectedHost) bool { return !c.Disabled })
}

// Placed reports whether the daemon chooses the host of the next task (tracked). A task that works in the project folder itself, or as an arena beside others, stays on the active host.
func (h *HomeState) Placed() bool {
	return h.CanPlace() && h.Automatic.Get() && h.Worktree.Get() && h.Count.Get() == 1
}

// SetAutomatic turns the choice by the daemon on or off. Turning it on gives the task its own worktree, without which it could not leave this host.
func (h *HomeState) SetAutomatic(on bool) {
	if err := h.Automatic.Set(on); err != nil {
		h.app.NotifyError(err.Error())
		return
	}
	if on {
		h.SetWorktree(true)
		h.Count.Set(1)
	}
}

// SetDefaultProvider starts new tasks with this provider and its saved model preferences. Keep following availability as the host's inventory changes.
func (h *HomeState) SetDefaultProvider(id string) {
	p := h.app.ProviderByID(id)
	if p == nil || !p.Enabled || p.Status != protocol.ProviderStatusReady {
		return
	}
	h.configChosen = false
	h.app.Chat.remember(id, "", "", "")
	h.Config.Set(h.app.NewSessionConfig(id))
}

// SetDefaultModel also updates the saved choice when returning to the CLI default (an empty model).
func (h *HomeState) SetDefaultModel(model string) {
	id := h.Config.GetUntracked().Provider
	if id == "" {
		return
	}
	h.app.Chat.changePreferences(protocol.SessionPreferenceChange{Provider: id, Model: &model})
	h.Config.Set(h.app.NewSessionConfig(id))
}

// SetProvider picks the new session's provider with the model and mode last used with it.
func (h *HomeState) SetProvider(id string) {
	h.configChosen = true
	h.Config.Set(h.app.NewSessionConfig(id))
}

// ConfigChosen reports whether the user picked the new session's settings, so that they no longer follow the host's defaults.
func (h *HomeState) ConfigChosen() bool { return h.configChosen }

// SetModel picks the new session's model.
func (h *HomeState) SetModel(id string) {
	h.configChosen = true
	h.Config.Update(func(c protocol.SessionConfig) protocol.SessionConfig {
		c.Model = id
		return c
	})
}

// SetProviderModel picks a model of any provider for the new session.
func (h *HomeState) SetProviderModel(provider, model string) {
	if h.Config.GetUntracked().Provider != provider {
		h.SetProvider(provider)
	}
	h.SetModel(model)
}

// SetMode picks the new session's mode.
func (h *HomeState) SetMode(id string) {
	h.configChosen = true
	h.Config.Update(func(c protocol.SessionConfig) protocol.SessionConfig {
		c.Mode = id
		return c
	})
}

// Dispatch starts the dispatch bar's task in a new workspace of the picked project, with its own worktree when the switch is on, or in Count arena lanes. Unless stay, it opens the workspace (Fleet's lanes for an arena); with stay the user stays on Home with an empty bar, ready for the next task. It reports whether it started one.
func (h *HomeState) Dispatch(stay bool) bool {
	if _, ok := h.start(stay); !ok {
		return false
	}
	if stay {
		h.FocusDispatch.Set(true)
	}
	return true
}

// DispatchQuick starts the dispatch bar's task as Dispatch does and leaves the window and its focus alone. It returns the key of the task's record, which stays in Dispatches when the task could not start.
func (h *HomeState) DispatchQuick() (string, bool) { return h.start(true) }

// start takes the task from the dispatch bar and launches it.
func (h *HomeState) start(stay bool) (string, bool) {
	r, ok := h.takeDispatch()
	if !ok {
		return "", false
	}
	h.app.RememberProjectWorktree(r.Path, r.Worktree)
	h.app.Chat.remember(r.Provider, r.Model, r.Mode, r.Thinking)
	h.launch(r, stay)
	return r.Key, true
}

// projectBaseWorkspace is the workspace on the project's own checkout at path that an arena branches from, "" when none is open.
func projectBaseWorkspace(workspaces []protocol.Workspace, path string) string {
	for _, w := range workspaces {
		if !w.Archived && w.ArenaGroupID == "" && w.Kind != protocol.WorkspaceKindWorktree && filepath.Clean(w.Cwd) == filepath.Clean(path) {
			return w.ID
		}
	}
	return ""
}
