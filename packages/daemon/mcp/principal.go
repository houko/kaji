//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Outside MCP clients authenticate as an access principal. Its permissions decide which tools a session lists and may call, and its session mode ceiling caps the modes of the sessions it starts, following T3 Code's outside-agent access levels.

// errCallerOnly is returned by tools that act as the calling session when an outside client calls them without naming a target.
var errCallerOnly = errors.New("this default is only available to sessions running inside Kaji; pass the target session ID explicitly")

type principalKey struct{}

// WithPrincipal attaches the access principal an outside MCP client authenticated as to a request context.
func WithPrincipal(ctx context.Context, p protocol.AccessPrincipal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the access principal of an outside MCP client, or nil for an in-daemon session or the owner.
func PrincipalFrom(ctx context.Context) *protocol.AccessPrincipal {
	p, ok := ctx.Value(principalKey{}).(protocol.AccessPrincipal)
	if !ok {
		return nil
	}
	return &p
}

// toolPermissions maps every tool to the permission a principal needs to see and call it. Reads need workspace.read; starting, messaging and steering sessions and writing to pull requests and issues needs workspace.write; workspaces, terminals, merges and destructive session operations need workspace.manage; schedules, heartbeats and workflows need automation.manage. A tool missing from this table is hidden from principals.
var toolPermissions = map[string]protocol.DaemonPermission{
	// Sessions
	"list_sessions":            protocol.PermWorkspaceRead,
	"get_session_status":       protocol.PermWorkspaceRead,
	"get_session_activity":     protocol.PermWorkspaceRead,
	"read_session":             protocol.PermWorkspaceRead,
	"list_pending_permissions": protocol.PermWorkspaceRead,
	"git_status":               protocol.PermWorkspaceRead,
	"search_chats":             protocol.PermWorkspaceRead,
	"find_sessions":            protocol.PermWorkspaceRead,
	"list_profiles":            protocol.PermWorkspaceRead,
	"create_session":           protocol.PermWorkspaceWrite,
	"send_session_prompt":      protocol.PermWorkspaceWrite,
	"send_session_message":     protocol.PermWorkspaceWrite,
	"wait_for_session":         protocol.PermWorkspaceWrite,
	"stop_session":             protocol.PermWorkspaceWrite,
	"cancel_session":           protocol.PermWorkspaceWrite,
	"respond_to_permission":    protocol.PermWorkspaceWrite,
	"update_session":           protocol.PermWorkspaceWrite,
	"set_session_mode":         protocol.PermWorkspaceWrite,
	"set_session_goal":         protocol.PermWorkspaceWrite,
	"set_session_limits":       protocol.PermWorkspaceWrite,
	"compact_session":          protocol.PermWorkspaceWrite,
	"archive_session":          protocol.PermWorkspaceWrite,
	"kill_session":             protocol.PermWorkspaceManage,
	"list_session_queue":       protocol.PermWorkspaceRead,
	"update_queued_message":    protocol.PermWorkspaceWrite,
	"remove_queued_message":    protocol.PermWorkspaceWrite,
	"move_queued_message":      protocol.PermWorkspaceWrite,
	"merge_queued_messages":    protocol.PermWorkspaceWrite,
	"send_queued_now":          protocol.PermWorkspaceWrite,
	"reply":                    protocol.PermWorkspaceWrite,
	"list_locks":               protocol.PermWorkspaceRead,
	"run_workflow":             protocol.PermAutomationManage,
	// Saved prompts: listing them reads, running one messages or starts a session.
	"list_prompts": protocol.PermWorkspaceRead,
	"run_prompt":   protocol.PermWorkspaceWrite,
	// Review session: requesting a review starts a reviewer session, and a reviewer's findings and verdict write review notes.
	"run_review":      protocol.PermWorkspaceWrite,
	"add_review_note": protocol.PermWorkspaceWrite,
	"finish_review":   protocol.PermWorkspaceWrite,

	// Hosts and providers
	"list_hosts": protocol.PermWorkspaceRead,
	// Asking to move a session only raises a confirmation card for the user.
	"request_session_move": protocol.PermWorkspaceWrite,
	// A proposed rule waits for the user too.
	"propose_project_rule": protocol.PermWorkspaceWrite,
	"list_providers":       protocol.PermWorkspaceRead,
	"list_models":          protocol.PermWorkspaceRead,
	"inspect_provider":     protocol.PermWorkspaceRead,

	// Workspaces, scripts and terminals. Terminal input runs arbitrary shell commands outside any session's approvals, so it needs workspace.manage.
	"list_workspaces":        protocol.PermWorkspaceRead,
	"get_current_workspace":  protocol.PermWorkspaceRead,
	"list_labels":            protocol.PermWorkspaceRead,
	"list_workspace_scripts": protocol.PermWorkspaceRead,
	"list_terminals":         protocol.PermWorkspaceRead,
	"capture_terminal":       protocol.PermWorkspaceRead,
	"start_workspace_script": protocol.PermWorkspaceWrite,
	"stop_workspace_script":  protocol.PermWorkspaceWrite,
	"set_workspace_snooze":   protocol.PermWorkspaceWrite,
	"set_workspace_status":   protocol.PermWorkspaceWrite,
	"set_workspace_mute":     protocol.PermWorkspaceWrite,
	"set_workspace_labels":   protocol.PermWorkspaceWrite,
	"regenerate_title":       protocol.PermWorkspaceWrite,
	"create_workspace":       protocol.PermWorkspaceManage,
	// Board cards plan work: reading them needs workspace.read, writing and moving them workspace.write, and starting one creates a workspace and session, so it needs workspace.manage like create_workspace.
	"list_board_cards":   protocol.PermWorkspaceRead,
	"create_board_card":  protocol.PermWorkspaceWrite,
	"update_board_card":  protocol.PermWorkspaceWrite,
	"move_board_card":    protocol.PermWorkspaceWrite,
	"start_board_card":   protocol.PermWorkspaceManage,
	"rename_workspace":   protocol.PermWorkspaceManage,
	"archive_workspace":  protocol.PermWorkspaceManage,
	"create_terminal":    protocol.PermWorkspaceManage,
	"kill_terminal":      protocol.PermWorkspaceManage,
	"send_terminal_keys": protocol.PermWorkspaceManage,

	// Schedules and heartbeats
	"list_schedules":    protocol.PermWorkspaceRead,
	"inspect_schedule":  protocol.PermWorkspaceRead,
	"schedule_logs":     protocol.PermWorkspaceRead,
	"create_schedule":   protocol.PermAutomationManage,
	"update_schedule":   protocol.PermAutomationManage,
	"pause_schedule":    protocol.PermAutomationManage,
	"resume_schedule":   protocol.PermAutomationManage,
	"delete_schedule":   protocol.PermAutomationManage,
	"run_schedule_once": protocol.PermAutomationManage,
	"create_heartbeat":  protocol.PermAutomationManage,
	"delete_heartbeat":  protocol.PermAutomationManage,
	"schedule_notify":   protocol.PermAutomationManage,

	// Change request watches
	"subscribe_change_request":   protocol.PermWorkspaceWrite,
	"unsubscribe_change_request": protocol.PermWorkspaceWrite,

	// Pull requests, CI and issues through the forge layer. A merge lands code on the base branch and cannot be taken back, so it needs workspace.manage.
	"pull_request_read":    protocol.PermWorkspaceRead,
	"ci_logs":              protocol.PermWorkspaceRead,
	"pull_request_create":  protocol.PermWorkspaceWrite,
	"pull_request_update":  protocol.PermWorkspaceWrite,
	"pull_request_respond": protocol.PermWorkspaceWrite,
	"pull_request_review":  protocol.PermWorkspaceWrite,
	"comment_on_issue":     protocol.PermWorkspaceWrite,
	"set_issue_state":      protocol.PermWorkspaceWrite,
	"pull_request_merge":   protocol.PermWorkspaceManage,

	// Browser automation
	"browser_list_hosts": protocol.PermWorkspaceRead,
	"browser_list_tabs":  protocol.PermWorkspaceRead,
	"browser_snapshot":   protocol.PermWorkspaceRead,
	"browser_screenshot": protocol.PermWorkspaceRead,
	// Operating the computer is what remote desktop's daemon.manage gates.
	"computer_displays":   protocol.PermDaemonManage,
	"computer_screenshot": protocol.PermDaemonManage,
	"computer_click":      protocol.PermDaemonManage,
	"computer_move":       protocol.PermDaemonManage,
	"computer_drag":       protocol.PermDaemonManage,
	"computer_scroll":     protocol.PermDaemonManage,
	"computer_type":       protocol.PermDaemonManage,
	"computer_key":        protocol.PermDaemonManage,
	"browser_logs":        protocol.PermWorkspaceRead,
	"browser_wait":        protocol.PermWorkspaceRead,
	"browser_new_tab":     protocol.PermWorkspaceWrite,
	"browser_close_tab":   protocol.PermWorkspaceWrite,
	"browser_resize":      protocol.PermWorkspaceWrite,
	"browser_click":       protocol.PermWorkspaceWrite,
	"browser_fill":        protocol.PermWorkspaceWrite,
	"browser_type":        protocol.PermWorkspaceWrite,
	"browser_keypress":    protocol.PermWorkspaceWrite,
	"browser_hover":       protocol.PermWorkspaceWrite,
	"browser_select":      protocol.PermWorkspaceWrite,
	"browser_drag":        protocol.PermWorkspaceWrite,
	"browser_upload":      protocol.PermWorkspaceWrite,
	"browser_scroll":      protocol.PermWorkspaceWrite,
	"browser_navigate":    protocol.PermWorkspaceWrite,
	"browser_back":        protocol.PermWorkspaceWrite,
	"browser_forward":     protocol.PermWorkspaceWrite,
	"browser_reload":      protocol.PermWorkspaceWrite,
	"browser_evaluate":    protocol.PermWorkspaceWrite,

	// Visuals. render_visual is only registered for Kaji sessions, so outside principals never see it.
	"render_visual": protocol.PermWorkspaceWrite,
}

// principalAllows reports whether p may use the named tool; unclassified tools are denied.
func principalAllows(p *protocol.AccessPrincipal, tool string) bool {
	need, ok := toolPermissions[tool]
	return ok && slices.Contains(p.Permissions, need)
}

// errReadOnlyCaller answers a side chat held to reading that calls a tool which does more.
var errReadOnlyCaller = errors.New("this side chat only reads, so it cannot use this tool; the user can allow changes with the switch of this side chat")

// readOnlyMayCall reports whether a session held to reading may use the named tool: one that reads, or one that only shows something in its own conversation.
func readOnlyMayCall(tool string) bool {
	return toolPermissions[tool] == protocol.PermWorkspaceRead || tool == "render_visual"
}

// callerReadOnly reports whether the calling session is held to reading now; the user may change that while it is connected.
func (c *catalog) callerReadOnly() bool {
	if c.owner == nil {
		return false
	}
	snap, ok := c.owner.sessions.Get(c.caller)
	return ok && snap.ReadOnly
}

// livePrincipal re-reads the session's principal at call time so a revocation, expiry or narrowed grant applies to sessions that are already open.
// Returning by value avoids heap-escaping the AccessPrincipal struct on every call.
func (c *catalog) livePrincipal() (protocol.AccessPrincipal, bool, error) {
	if c.principal == nil {
		return protocol.AccessPrincipal{}, false, nil
	}
	resolve := c.resolvePrincipal
	if c.owner != nil {
		resolve = c.owner.deps.Principal
	}
	if resolve == nil {
		return *c.principal, true, nil
	}
	p, ok := resolve(c.principal.ID)
	if !ok {
		return protocol.AccessPrincipal{}, false, errors.New("access revoked or expired")
	}
	return p, true, nil
}

// authorize gates a tool call by the session principal's current permissions.
func (c *catalog) authorize(tool string) error {
	p, has, err := c.livePrincipal()
	if err != nil || !has {
		return err
	}
	if !principalAllows(&p, tool) {
		return fmt.Errorf("permission denied: %s requires %s", tool, toolPermissions[tool])
	}
	return nil
}

// authorizeAndCheckReadDir runs authorize and checkReadDir with a single livePrincipal and toolPermissions lookup.
func (c *catalog) authorizeAndCheckReadDir(ctx context.Context, tool string, args any) error {
	p, has, err := c.livePrincipal()
	if err != nil || !has {
		return err
	}
	need, ok := toolPermissions[tool]
	if !ok || !slices.Contains(p.Permissions, need) {
		return fmt.Errorf("permission denied: %s requires %s", tool, need)
	}
	if need != protocol.PermWorkspaceRead || slices.Contains(p.Permissions, protocol.PermWorkspaceWrite) {
		return nil
	}
	return c.checkReadDirArgs(ctx, args)
}

// authorizeAndCheckReadDirTyped avoids reflection and interface boxing for typed tool inputs.
func authorizeAndCheckReadDirTyped[In any](c *catalog, ctx context.Context, tool string, need protocol.DaemonPermission, permKnown, needsCwd bool, in *In, spec cwdFieldSpec) error {
	p, has, err := c.livePrincipal()
	if err != nil || !has {
		return err
	}
	if !permKnown || !slices.Contains(p.Permissions, need) {
		return fmt.Errorf("permission denied: %s requires %s", tool, need)
	}
	if !needsCwd || slices.Contains(p.Permissions, protocol.PermWorkspaceWrite) {
		return nil
	}
	var (
		cwd     string
		present bool
	)
	if spec.directOffset {
		base := unsafe.Pointer(in)
		if spec.derefRoot {
			ptr := *(*unsafe.Pointer)(base)
			if ptr == nil {
				return nil
			}
			base = ptr
		}
		if spec.isPtr {
			sp := *(**string)(unsafe.Add(base, spec.offset))
			if sp == nil {
				return nil
			}
			cwd, present = *sp, true
		} else {
			s := *(*string)(unsafe.Add(base, spec.offset))
			if spec.omitEmpty && s == "" {
				return nil
			}
			cwd, present = s, true
		}
	} else {
		cwd, present, err = extractCwd(*in)
		if err != nil || !present {
			return err
		}
	}
	if !present {
		return nil
	}
	return c.callReadDir(ctx, cwd)
}

type cwdFieldSpec struct {
	found        bool
	useJSON      bool
	index        []int
	singleIdx    int
	offset       uintptr
	directOffset bool
	derefRoot    bool
	isPtr        bool
	omitEmpty    bool
}

var (
	cwdFieldCache     sync.Map // reflect.Type -> cwdFieldSpec
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
)

func lookupCwdFieldSpec(t reflect.Type) cwdFieldSpec {
	if v, ok := cwdFieldCache.Load(t); ok {
		return v.(cwdFieldSpec)
	}
	spec := computeCwdFieldSpec(t)
	cwdFieldCache.Store(t, spec)
	return spec
}

func computeCwdFieldSpec(t reflect.Type) cwdFieldSpec {
	if t == nil {
		return cwdFieldSpec{singleIdx: -1}
	}
	if t.Implements(jsonMarshalerType) || (t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(jsonMarshalerType)) {
		return cwdFieldSpec{useJSON: true, singleIdx: -1}
	}
	derefRoot := false
	if t.Kind() == reflect.Pointer {
		derefRoot = true
		t = t.Elem()
		if t.Implements(jsonMarshalerType) {
			return cwdFieldSpec{useJSON: true, singleIdx: -1}
		}
	}
	if t.Kind() != reflect.Struct {
		return cwdFieldSpec{useJSON: true, singleIdx: -1}
	}
	var find func(st reflect.Type, prefix []int, baseOff uintptr) (cwdFieldSpec, bool)
	find = func(st reflect.Type, prefix []int, baseOff uintptr) (cwdFieldSpec, bool) {
		for i := 0; i < st.NumField(); i++ {
			f := st.Field(i)
			if !f.IsExported() && !f.Anonymous {
				continue
			}
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			if f.Anonymous && name == "" {
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					// Embedded pointer struct: fall back to JSON to preserve exact nil-pointer semantics.
					return cwdFieldSpec{useJSON: true, singleIdx: -1}, true
				}
				if ft.Kind() == reflect.Struct {
					idx := append(append([]int(nil), prefix...), i)
					if sub, ok := find(ft, idx, baseOff+f.Offset); ok {
						return sub, true
					}
					continue
				}
			}
			jsonName := name
			if jsonName == "" {
				jsonName = f.Name
			}
			if strings.EqualFold(jsonName, "cwd") {
				idx := append(append([]int(nil), prefix...), i)
				singleIdx := -1
				if len(idx) == 1 {
					singleIdx = idx[0]
				}
				omitEmpty := strings.Contains(opts, "omitempty") || strings.Contains(opts, "omitzero")
				switch {
				case f.Type.Kind() == reflect.String:
					return cwdFieldSpec{found: true, index: idx, singleIdx: singleIdx, offset: baseOff + f.Offset, directOffset: true, derefRoot: derefRoot, omitEmpty: omitEmpty}, true
				case f.Type.Kind() == reflect.Pointer && f.Type.Elem().Kind() == reflect.String:
					return cwdFieldSpec{found: true, index: idx, singleIdx: singleIdx, offset: baseOff + f.Offset, directOffset: true, derefRoot: derefRoot, isPtr: true, omitEmpty: omitEmpty}, true
				default:
					return cwdFieldSpec{useJSON: true, singleIdx: -1}, true
				}
			}
		}
		return cwdFieldSpec{singleIdx: -1}, false
	}
	if spec, ok := find(t, nil, 0); ok {
		return spec
	}
	return cwdFieldSpec{singleIdx: -1}
}

func extractCwd(args any) (cwd string, present bool, err error) {
	if args == nil {
		return "", false, nil
	}
	t := reflect.TypeOf(args)
	spec := lookupCwdFieldSpec(t)
	if !spec.useJSON {
		if !spec.found {
			return "", false, nil
		}
		v := reflect.ValueOf(args)
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return "", false, nil
			}
			v = v.Elem()
		}
		var fv reflect.Value
		if spec.singleIdx >= 0 {
			fv = v.Field(spec.singleIdx)
		} else {
			fv = v.FieldByIndex(spec.index)
		}
		if spec.isPtr {
			if fv.IsNil() {
				return "", false, nil
			}
			return fv.Elem().String(), true, nil
		}
		s := fv.String()
		if spec.omitEmpty && s == "" {
			return "", false, nil
		}
		return s, true, nil
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return "", false, err
	}
	var in struct {
		Cwd *string `json:"cwd"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", false, err
	}
	if in.Cwd == nil {
		return "", false, nil
	}
	return *in.Cwd, true, nil
}

// checkReadDir keeps the cwd of a read tool inside the registered workspaces when the session principal has no workspace.write, as the daemon does for read-only sessions. An optional cwd left out is the tool's to resolve.
func (c *catalog) checkReadDir(ctx context.Context, tool string, args any) error {
	p, has, err := c.livePrincipal()
	if err != nil || !has {
		return err
	}
	return c.checkReadDirWithPrincipal(ctx, &p, tool, args)
}

func (c *catalog) checkReadDirWithPrincipal(ctx context.Context, p *protocol.AccessPrincipal, tool string, args any) error {
	if toolPermissions[tool] != protocol.PermWorkspaceRead || slices.Contains(p.Permissions, protocol.PermWorkspaceWrite) {
		return nil
	}
	return c.checkReadDirArgs(ctx, args)
}

func (c *catalog) checkReadDirArgs(ctx context.Context, args any) error {
	cwd, present, err := extractCwd(args)
	if err != nil || !present {
		return err
	}
	return c.callReadDir(ctx, cwd)
}

func (c *catalog) callReadDir(ctx context.Context, cwd string) error {
	readDir := c.readDir
	if c.owner != nil {
		readDir = c.owner.deps.ReadDir
	}
	if readDir == nil {
		return errors.New("permission denied: this client cannot read directories")
	}
	return readDir(ctx, cwd)
}

// clampMode limits a requested session mode to the session principal's ceiling; sessions without a principal keep the mode unchanged.
func (c *catalog) clampMode(mode string) (string, error) {
	p, has, err := c.livePrincipal()
	if err != nil || !has {
		return mode, err
	}
	return protocol.ClampSessionMode(mode, p.SessionModeCeiling()), nil
}

// checkSessionMode refuses to drive an existing local session whose mode is above the session principal's ceiling, so a supervised client cannot steer an approval-skipping session someone else started.
func (c *catalog) checkSessionMode(am *session.Manager, sessionID string) error {
	p, has, err := c.livePrincipal()
	if err != nil || !has {
		return err
	}
	snap, ok := am.Get(sessionID)
	if !ok {
		return nil
	}
	ceiling := p.SessionModeCeiling()
	if protocol.ClampSessionMode(snap.Mode, ceiling) != snap.Mode {
		return fmt.Errorf("session %s runs in %s mode, above this client's maximum (%s)", sessionID, snap.Mode, ceiling)
	}
	return nil
}
