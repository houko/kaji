//go:build !js

package server

import (
	"encoding/binary"
	"encoding/json"
	"hash/maphash"
	"math"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// directoryMaxTombstones bounds remembered removals per collection; a cursor older than the oldest dropped tombstone gets a snapshot.
const directoryMaxTombstones = 5000

// directorySync sequences the daemon directory (projects, workspaces, sessions) with one epoch and a shared monotonic sequence (Paseo VersionedCollection). Each sync reconciles the collections against the live store, so a value's sequence advances only when its content changed, and removals become tombstones.
type directorySync struct {
	// fetchMu serializes list-then-reconcile, so a request that listed the store earlier can never reconcile after a later one and roll values back.
	fetchMu    sync.Mutex
	mu         sync.Mutex
	epoch      string
	seq        int64
	expiredSeq int64
	projects   *versionedSet[protocol.Project]
	workspaces *versionedSet[protocol.Workspace]
	sessions   *versionedSet[protocol.SessionSnapshot]
}

type valueFingerprint [2]uint64

type versionedValue[T any] struct {
	seq         int64
	fingerprint valueFingerprint
	value       T
}

type tombstone struct {
	id  string
	seq int64
}

type versionedSet[T any] struct {
	values       map[string]versionedValue[T]
	tombstones   []tombstone // ordered by seq
	tombstoneSet map[string]struct{}
	seen         map[string]struct{}
	maxSeq       int64
}

func newVersionedSet[T any]() *versionedSet[T] {
	return &versionedSet[T]{
		values: make(map[string]versionedValue[T]),
		seen:   make(map[string]struct{}),
	}
}

func newDirectorySync() *directorySync {
	return &directorySync{
		epoch:      uuid.NewString(),
		projects:   newVersionedSet[protocol.Project](),
		workspaces: newVersionedSet[protocol.Workspace](),
		sessions:   newVersionedSet[protocol.SessionSnapshot](),
	}
}

// --- Zero-allocation 128-bit structural fingerprinting ---

var (
	fpSeed1           = maphash.MakeSeed()
	fpSeed2           = maphash.MakeSeed()
	timeReflectType   = reflect.TypeOf(time.Time{})
	rawMsgReflectType = reflect.TypeOf(json.RawMessage{})
	stringSliceType   = reflect.TypeOf([]string{})
	stringMapType     = reflect.TypeOf(map[string]string{})
	structPlansCache  sync.Map // reflect.Type -> []structFieldPlan
	structHasherPool  = sync.Pool{New: func() any { return newStructHasher() }}
)

type structFieldPlan struct {
	index     int
	omitempty bool
	isTime    bool
	isStrList bool
	isStrMap  bool
	kind      reflect.Kind
}

func getStructPlan(t reflect.Type) []structFieldPlan {
	if cached, ok := structPlansCache.Load(t); ok {
		return cached.([]structFieldPlan)
	}
	n := t.NumField()
	plan := make([]structFieldPlan, 0, n)
	for i := 0; i < n; i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		omitempty := strings.Contains(tag, ",omitempty")
		ft := f.Type
		plan = append(plan, structFieldPlan{
			index:     i,
			omitempty: omitempty,
			isTime:    ft == timeReflectType,
			isStrList: ft == stringSliceType,
			isStrMap:  ft == stringMapType,
			kind:      ft.Kind(),
		})
	}
	actual, _ := structPlansCache.LoadOrStore(t, plan)
	return actual.([]structFieldPlan)
}

type structHasher struct {
	scratch    []byte
	keyScratch []string
}

func newStructHasher() *structHasher {
	return &structHasher{
		scratch: make([]byte, 0, 1024),
	}
}

func (sh *structHasher) reset() {
	sh.scratch = sh.scratch[:0]
}

func (sh *structHasher) sum() valueFingerprint {
	return valueFingerprint{
		maphash.Bytes(fpSeed1, sh.scratch),
		maphash.Bytes(fpSeed2, sh.scratch),
	}
}

func (sh *structHasher) writeByte(b byte) {
	sh.scratch = append(sh.scratch, b)
}

func (sh *structHasher) writeBool(v bool) {
	if v {
		sh.scratch = append(sh.scratch, 1)
	} else {
		sh.scratch = append(sh.scratch, 0)
	}
}

func (sh *structHasher) writeUint64(v uint64) {
	sh.scratch = binary.LittleEndian.AppendUint64(sh.scratch, v)
}

func (sh *structHasher) writeString(s string) {
	sh.scratch = binary.LittleEndian.AppendUint64(sh.scratch, uint64(len(s)))
	sh.scratch = append(sh.scratch, s...)
}

func (sh *structHasher) writeBytes(b []byte) {
	sh.scratch = binary.LittleEndian.AppendUint64(sh.scratch, uint64(len(b)))
	sh.scratch = append(sh.scratch, b...)
}

func (sh *structHasher) writeTime(t time.Time) {
	sh.scratch = binary.LittleEndian.AppendUint64(sh.scratch, uint64(t.Unix()))
	sh.scratch = binary.LittleEndian.AppendUint64(sh.scratch, uint64(t.Nanosecond()))
	_, off := t.Zone()
	sh.scratch = binary.LittleEndian.AppendUint64(sh.scratch, uint64(off))
}

func (sh *structHasher) writeTimePtr(t *time.Time) {
	if t == nil {
		sh.scratch = append(sh.scratch, 0)
		return
	}
	sh.scratch = append(sh.scratch, 1)
	sh.writeTime(*t)
}

func (sh *structHasher) writeStringSlice(s []string, omitempty bool) {
	if len(s) == 0 {
		if omitempty || s == nil {
			sh.scratch = append(sh.scratch, 0)
		} else {
			sh.scratch = append(sh.scratch, 1)
		}
		return
	}
	sh.scratch = append(sh.scratch, 2)
	sh.scratch = binary.LittleEndian.AppendUint64(sh.scratch, uint64(len(s)))
	for _, item := range s {
		sh.writeString(item)
	}
}

func (sh *structHasher) writeStringMap(m map[string]string, omitempty bool) {
	if len(m) == 0 {
		if omitempty || m == nil {
			sh.scratch = append(sh.scratch, 0)
		} else {
			sh.scratch = append(sh.scratch, 1)
		}
		return
	}
	sh.scratch = append(sh.scratch, 2)
	sh.scratch = binary.LittleEndian.AppendUint64(sh.scratch, uint64(len(m)))
	if len(m) == 1 {
		for k, v := range m {
			sh.writeString(k)
			sh.writeString(v)
		}
		return
	}
	keys := sh.keyScratch[:0]
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		sh.writeString(k)
		sh.writeString(m[k])
	}
	clear(keys)
	sh.keyScratch = keys[:0]
}

// Fast-path field-count guards: if a future change adds a field to one of the three directory structs,
// hashing automatically falls back to reflection until the typed hasher is updated.
var (
	projectTypedFast   = reflect.TypeOf(protocol.Project{}).NumField() == 18
	workspaceTypedFast = reflect.TypeOf(protocol.Workspace{}).NumField() == 42
	sessionTypedFast   = reflect.TypeOf(protocol.SessionSnapshot{}).NumField() == 57 &&
		reflect.TypeOf(protocol.SessionPersistenceHandle{}).NumField() == 4 &&
		reflect.TypeOf(protocol.SessionUsage{}).NumField() == 6 &&
		reflect.TypeOf(protocol.SessionWaitingOn{}).NumField() == 3 &&
		reflect.TypeOf(protocol.SessionRecap{}).NumField() == 5 &&
		reflect.TypeOf(protocol.RuleProposal{}).NumField() == 4 &&
		reflect.TypeOf(protocol.AutoCompactSetting{}).NumField() == 2 &&
		reflect.TypeOf(protocol.PermissionRule{}).NumField() == 4 &&
		reflect.TypeOf(protocol.LaterMessage{}).NumField() == 6
)

func (sh *structHasher) writeFloat64(f float64) {
	if f == 0 {
		f = 0
	}
	sh.writeUint64(math.Float64bits(f))
}

func (sh *structHasher) hashProject(p *protocol.Project) valueFingerprint {
	sh.reset()
	if !projectTypedFast {
		sh.hashValue(reflect.ValueOf(p).Elem(), false)
		return sh.sum()
	}
	sh.writeString(p.ID)
	sh.writeString(p.Name)
	sh.writeString(p.Path)
	sh.writeBool(p.IsGitRepo)
	sh.writeString(p.DefaultBranch)
	sh.writeString(p.RemoteURL)
	sh.writeString(p.IconColor)
	sh.writeString(p.CustomIcon)
	sh.writeString(p.WorktreeSetup)
	if len(p.Scripts) == 0 {
		sh.writeByte(0)
	} else {
		sh.hashValue(reflect.ValueOf(&p.Scripts).Elem(), true)
	}
	sh.writeUint64(uint64(p.Sequence))
	sh.writeTime(p.CreatedAt)
	sh.writeTime(p.UpdatedAt)
	sh.writeStringSlice(p.AllowedSetupHashes, true)
	sh.writeStringSlice(p.SharedPaths, true)
	if p.Cleanup == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(p.Cleanup).Elem(), false)
	}
	sh.writeString(string(p.ShipMode))
	sh.writeString(p.ShipPrompt)
	return sh.sum()
}

func (sh *structHasher) hashWorkspace(w *protocol.Workspace) valueFingerprint {
	sh.reset()
	if !workspaceTypedFast {
		sh.hashValue(reflect.ValueOf(w).Elem(), false)
		return sh.sum()
	}
	sh.writeString(w.ID)
	sh.writeString(w.ProjectID)
	sh.writeString(w.Title)
	sh.writeString(string(w.TitleSource))
	sh.writeString(w.Cwd)
	sh.writeString(string(w.Kind))
	sh.writeString(w.Branch)
	sh.writeString(w.BaseBranch)
	sh.writeBool(w.Pinned)
	sh.writeBool(w.Archived)
	sh.writeStringSlice(w.LabelIDs, true)
	sh.writeString(string(w.BoardStatus))
	sh.writeStringMap(w.Env, true)
	sh.writeString(w.ArenaGroupID)
	sh.writeString(w.ArenaPrompt)
	if w.CheckoutStatus == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(w.CheckoutStatus).Elem(), false)
	}
	sh.writeStringSlice(w.ActiveSessionIDs, true)
	sh.writeUint64(uint64(w.Sequence))
	sh.writeTime(w.CreatedAt)
	sh.writeTime(w.UpdatedAt)
	sh.writeTimePtr(w.ArchivedAt)
	sh.writeString(w.OriginalWorkDir)
	sh.writeString(w.ArenaStart)
	if w.ArenaCheck == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(w.ArenaCheck).Elem(), false)
	}
	sh.writeStringSlice(w.ArchivedSessionIDs, true)
	sh.writeStringSlice(w.RepositoryWorktrees, true)
	sh.writeStringSlice(w.ExtraDirs, true)
	if w.WorktreeRemovalError == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(w.WorktreeRemovalError).Elem(), false)
	}
	sh.writeUint64(uint64(w.WorktreePort))
	sh.writeBool(w.SetupBlocked)
	sh.writeString(w.AutoArchivedPRURL)
	if w.UntrustedSource == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(w.UntrustedSource).Elem(), false)
	}
	sh.writeTimePtr(w.SnoozedUntil)
	sh.writeString(w.Comment)
	sh.writeTimePtr(w.CommentUpdatedAt)
	sh.writeString(w.ParentWorkspaceID)
	sh.writeString(string(w.CreatedBy))
	sh.writeString(w.CreatorSessionID)
	sh.writeString(w.BoardCardID)
	sh.writeBool(w.Muted)
	sh.writeTimePtr(w.MutedUntil)
	sh.writeString(w.Color)
	return sh.sum()
}

func (sh *structHasher) hashSessionSnapshot(a *protocol.SessionSnapshot) valueFingerprint {
	sh.reset()
	if !sessionTypedFast {
		sh.hashValue(reflect.ValueOf(a).Elem(), false)
		return sh.sum()
	}
	if len(a.Rules) == 0 {
		sh.writeByte(0)
	} else {
		sh.hashValue(reflect.ValueOf(&a.Rules).Elem(), true)
	}
	sh.writeString(a.ID)
	sh.writeString(a.WorkspaceID)
	sh.writeString(a.ProjectID)
	sh.writeString(a.Cwd)
	sh.writeString(a.Title)
	sh.writeString(string(a.TitleSource))
	sh.writeString(a.Provider)
	sh.writeString(a.Model)
	sh.writeString(a.Mode)
	sh.writeString(a.ThinkingOption)
	sh.writeString(string(a.Status))
	sh.writeString(a.ActiveTurnID)
	sh.writeString(a.ParentSessionID)
	sh.writeBool(a.Archived)
	sh.writeBool(a.AttentionRequired)
	sh.writeString(a.AttentionReason)
	sh.writeTimePtr(a.AttentionTimestamp)
	sh.writeString(a.LastError)
	if a.Persistence == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.writeString(a.Persistence.Provider)
		sh.writeString(a.Persistence.ProviderSessionID)
		sh.writeString(a.Persistence.NativeHandle)
		if len(a.Persistence.Metadata) == 0 {
			sh.writeByte(0)
		} else {
			sh.hashValue(reflect.ValueOf(&a.Persistence.Metadata).Elem(), true)
		}
	}
	if a.Usage == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.writeUint64(uint64(a.Usage.InputTokens))
		sh.writeUint64(uint64(a.Usage.CachedInputTokens))
		sh.writeUint64(uint64(a.Usage.OutputTokens))
		sh.writeFloat64(a.Usage.TotalCostUSD)
		sh.writeUint64(uint64(a.Usage.ContextWindowMaxTokens))
		sh.writeUint64(uint64(a.Usage.ContextWindowUsed))
	}
	if len(a.Metrics) == 0 {
		sh.writeByte(0)
	} else {
		sh.hashValue(reflect.ValueOf(&a.Metrics).Elem(), true)
	}
	if len(a.PendingPermissions) == 0 {
		sh.writeByte(0)
	} else {
		sh.hashValue(reflect.ValueOf(&a.PendingPermissions).Elem(), true)
	}
	if len(a.PendingQuestions) == 0 {
		sh.writeByte(0)
	} else {
		sh.hashValue(reflect.ValueOf(&a.PendingQuestions).Elem(), true)
	}
	if len(a.QueuedMessages) == 0 {
		sh.writeByte(0)
	} else {
		sh.hashValue(reflect.ValueOf(&a.QueuedMessages).Elem(), true)
	}
	sh.writeStringMap(a.Labels, true)
	if len(a.ProviderOptions) == 0 {
		sh.writeByte(0)
	} else {
		sh.hashValue(reflect.ValueOf(&a.ProviderOptions).Elem(), true)
	}
	sh.writeUint64(uint64(a.Epoch))
	sh.writeUint64(uint64(a.LastSequence))
	sh.writeUint64(uint64(a.Sequence))
	sh.writeTime(a.CreatedAt)
	sh.writeTime(a.UpdatedAt)
	sh.writeTimePtr(a.TurnStartedAt)
	sh.writeString(string(a.Activity))
	if len(a.BackgroundWork) == 0 {
		sh.writeByte(0)
	} else {
		sh.hashValue(reflect.ValueOf(&a.BackgroundWork).Elem(), true)
	}
	if len(a.ProviderSubagents) == 0 {
		sh.writeByte(0)
	} else {
		sh.hashValue(reflect.ValueOf(&a.ProviderSubagents).Elem(), true)
	}
	if a.WaitingOn == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.writeStringSlice(a.WaitingOn.SessionIDs, true)
		sh.writeUint64(uint64(a.WaitingOn.Subagents))
		sh.writeString(a.WaitingOn.Lock)
	}
	if a.UsageLimit == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(a.UsageLimit).Elem(), false)
	}
	if a.Goal == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(a.Goal).Elem(), false)
	}
	if a.Progress == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(a.Progress).Elem(), false)
	}
	if a.Limits == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(a.Limits).Elem(), false)
	}
	sh.writeString(a.LastUserText)
	sh.writeString(a.LastAssistantText)
	if a.Recap == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.writeString(a.Recap.Text)
		sh.writeString(a.Recap.Ask)
		sh.writeUint64(uint64(a.Recap.Epoch))
		sh.writeUint64(uint64(a.Recap.Sequence))
		sh.writeTime(a.Recap.CreatedAt)
	}
	sh.writeString(a.SideChatOf)
	if a.MoveProposal == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(a.MoveProposal).Elem(), false)
	}
	if len(a.RuleProposals) == 0 {
		sh.writeByte(0)
	} else {
		sh.writeByte(2)
		sh.writeUint64(uint64(len(a.RuleProposals)))
		for i := range a.RuleProposals {
			rp := &a.RuleProposals[i]
			sh.writeString(rp.ID)
			sh.writeString(rp.Text)
			sh.writeString(rp.Reason)
			sh.writeTime(rp.CreatedAt)
		}
	}
	if a.AutoCompact == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.writeBool(a.AutoCompact.Enabled)
		sh.writeUint64(uint64(a.AutoCompact.ThresholdPercent))
	}
	if len(a.PermissionRules) == 0 {
		sh.writeByte(0)
	} else {
		sh.writeByte(2)
		sh.writeUint64(uint64(len(a.PermissionRules)))
		for i := range a.PermissionRules {
			pr := &a.PermissionRules[i]
			sh.writeString(pr.ID)
			sh.writeString(pr.Tool)
			sh.writeString(pr.Command)
			sh.writeBool(pr.Exact)
		}
	}
	if len(a.LaterMessages) == 0 {
		sh.writeByte(0)
	} else {
		sh.writeByte(2)
		sh.writeUint64(uint64(len(a.LaterMessages)))
		for i := range a.LaterMessages {
			lm := &a.LaterMessages[i]
			sh.writeString(lm.ID)
			sh.writeString(lm.Text)
			if len(lm.Attachments) == 0 {
				sh.writeByte(0)
			} else {
				sh.hashValue(reflect.ValueOf(&lm.Attachments).Elem(), true)
			}
			sh.writeTime(lm.SendAt)
			sh.writeTime(lm.CreatedAt)
			sh.writeString(lm.Error)
		}
	}
	sh.writeUint64(uint64(a.CompactionCount))
	sh.writeBool(a.Muted)
	sh.writeTimePtr(a.MutedUntil)
	sh.writeString(a.ProfileID)
	sh.writeString(a.ProfileName)
	sh.writeString(a.WorkFolder)
	if a.Finish == nil {
		sh.writeByte(0)
	} else {
		sh.writeByte(1)
		sh.hashValue(reflect.ValueOf(a.Finish).Elem(), false)
	}
	return sh.sum()
}

func (sh *structHasher) hashValue(v reflect.Value, omitempty bool) {
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			sh.writeByte(1)
		} else {
			sh.writeByte(0)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		sh.writeUint64(uint64(v.Int()))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		sh.writeUint64(v.Uint())
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if f == 0 {
			f = 0 // normalize -0.0
		}
		sh.writeUint64(math.Float64bits(f))
	case reflect.String:
		sh.writeString(v.String())
	case reflect.Pointer:
		if v.IsNil() {
			sh.writeByte(0)
			return
		}
		sh.writeByte(1)
		sh.hashValue(v.Elem(), false)
	case reflect.Interface:
		if v.IsNil() {
			sh.writeByte(0)
			return
		}
		sh.writeByte(1)
		elem := v.Elem()
		sh.writeString(elem.Type().String())
		sh.hashValue(elem, false)
	case reflect.Slice:
		if v.Type() == rawMsgReflectType {
			b := v.Bytes()
			if len(b) == 0 {
				if omitempty || b == nil {
					sh.writeByte(0)
				} else {
					sh.writeByte(1)
				}
				return
			}
			sh.writeByte(2)
			sh.writeBytes(b)
			return
		}
		n := v.Len()
		if n == 0 {
			if omitempty || v.IsNil() {
				sh.writeByte(0)
			} else {
				sh.writeByte(1)
			}
			return
		}
		sh.writeByte(2)
		sh.writeUint64(uint64(n))
		if v.Type().Elem().Kind() == reflect.Uint8 {
			sh.writeBytes(v.Bytes())
			return
		}
		for i := 0; i < n; i++ {
			sh.hashValue(v.Index(i), false)
		}
	case reflect.Array:
		n := v.Len()
		sh.writeUint64(uint64(n))
		for i := 0; i < n; i++ {
			sh.hashValue(v.Index(i), false)
		}
	case reflect.Map:
		n := v.Len()
		if n == 0 {
			if omitempty || v.IsNil() {
				sh.writeByte(0)
			} else {
				sh.writeByte(1)
			}
			return
		}
		sh.writeByte(2)
		sh.writeUint64(uint64(n))
		if v.Type().Key().Kind() != reflect.String {
			b, _ := json.Marshal(v.Interface())
			sh.writeBytes(b)
			return
		}
		if n == 1 {
			iter := v.MapRange()
			iter.Next()
			sh.writeString(iter.Key().String())
			sh.hashValue(iter.Value(), false)
			return
		}
		keys := make([]string, 0, n)
		iter := v.MapRange()
		for iter.Next() {
			keys = append(keys, iter.Key().String())
		}
		slices.Sort(keys)
		for _, k := range keys {
			sh.writeString(k)
			sh.hashValue(v.MapIndex(reflect.ValueOf(k)), false)
		}
	case reflect.Struct:
		if v.Type() == timeReflectType {
			if v.CanAddr() {
				sh.writeTime(*v.Addr().Interface().(*time.Time))
			} else {
				sh.writeTime(v.Interface().(time.Time))
			}
			return
		}
		plan := getStructPlan(v.Type())
		for _, fp := range plan {
			fv := v.Field(fp.index)
			switch {
			case fp.isTime:
				if fv.CanAddr() {
					sh.writeTime(*fv.Addr().Interface().(*time.Time))
				} else {
					sh.writeTime(fv.Interface().(time.Time))
				}
			case fp.isStrList && fv.CanAddr():
				sh.writeStringSlice(*fv.Addr().Interface().(*[]string), fp.omitempty)
			case fp.isStrMap && fv.CanAddr():
				sh.writeStringMap(*fv.Addr().Interface().(*map[string]string), fp.omitempty)
			case fp.kind == reflect.String:
				sh.writeString(fv.String())
			case fp.kind == reflect.Bool:
				if fv.Bool() {
					sh.writeByte(1)
				} else {
					sh.writeByte(0)
				}
			case fp.kind == reflect.Int || fp.kind == reflect.Int64 || fp.kind == reflect.Int32:
				sh.writeUint64(uint64(fv.Int()))
			default:
				sh.hashValue(fv, fp.omitempty)
			}
		}
	}
}

func computeFingerprint[T any](sh *structHasher, v *T) valueFingerprint {
	switch x := any(v).(type) {
	case *protocol.Project:
		return sh.hashProject(x)
	case *protocol.Workspace:
		return sh.hashWorkspace(x)
	case *protocol.SessionSnapshot:
		return sh.hashSessionSnapshot(x)
	}
	sh.reset()
	sh.hashValue(reflect.ValueOf(v).Elem(), false)
	return sh.sum()
}

// reconcile replaces the set's contents with current, assigning new sequences to changed or new values and tombstones to vanished ones.
func reconcile[T any](ds *directorySync, set *versionedSet[T], current []T, id func(*T) string, hash func(*structHasher, *T) valueFingerprint) {
	sh := structHasherPool.Get().(*structHasher)
	defer func() {
		if cap(sh.scratch) <= 64<<10 {
			structHasherPool.Put(sh)
		}
	}()

	clear(set.seen)
	for i := range current {
		key := id(&current[i])
		set.seen[key] = struct{}{}
		fp := hash(sh, &current[i])
		if prev, ok := set.values[key]; ok && prev.fingerprint == fp {
			continue
		}
		ds.seq++
		set.maxSeq = ds.seq
		set.values[key] = versionedValue[T]{seq: ds.seq, fingerprint: fp, value: current[i]}
		set.dropTombstone(key)
	}
	if len(set.values) > len(set.seen) {
		ids := make([]string, 0, len(set.values)-len(set.seen))
		for key := range set.values {
			if _, ok := set.seen[key]; !ok {
				ids = append(ids, key)
			}
		}
		sort.Strings(ids)
		for _, key := range ids {
			delete(set.values, key)
			ds.seq++
			set.maxSeq = ds.seq
			set.tombstones = append(set.tombstones, tombstone{id: key, seq: ds.seq})
			if set.tombstoneSet == nil {
				set.tombstoneSet = make(map[string]struct{})
			}
			set.tombstoneSet[key] = struct{}{}
		}
		for len(set.tombstones) > directoryMaxTombstones {
			oldest := set.tombstones[0]
			if oldest.seq > ds.expiredSeq {
				ds.expiredSeq = oldest.seq
			}
			delete(set.tombstoneSet, oldest.id)
			set.tombstones = set.tombstones[1:]
		}
	}
}

func (s *versionedSet[T]) dropTombstone(id string) {
	if len(s.tombstones) == 0 {
		return
	}
	if _, ok := s.tombstoneSet[id]; !ok {
		return
	}
	delete(s.tombstoneSet, id)
	for i, t := range s.tombstones {
		if t.id == id {
			s.tombstones = append(s.tombstones[:i], s.tombstones[i+1:]...)
			return
		}
	}
}

// after returns values changed after seq (all values when snapshot) ordered by sequence, and removals after seq.
func (s *versionedSet[T]) after(seq int64, snapshot bool) ([]T, []string) {
	if !snapshot && s.maxSeq <= seq {
		return []T{}, nil
	}
	type item struct {
		seq int64
		v   T
	}
	var items []item
	if snapshot {
		items = make([]item, 0, len(s.values))
	}
	for _, v := range s.values {
		if snapshot || v.seq > seq {
			items = append(items, item{v.seq, v.value})
		}
	}
	if len(items) > 1 {
		sort.Slice(items, func(i, j int) bool { return items[i].seq < items[j].seq })
	}
	values := make([]T, len(items))
	for i, it := range items {
		values[i] = it.v
	}
	var removed []string
	if !snapshot && len(s.tombstones) > 0 {
		start := sort.Search(len(s.tombstones), func(i int) bool { return s.tombstones[i].seq > seq })
		if start < len(s.tombstones) {
			removed = make([]string, 0, len(s.tombstones)-start)
			for _, t := range s.tombstones[start:] {
				removed = append(removed, t.id)
			}
		}
	}
	return values, removed
}

// read reconciles against the given lists and answers a cursor with changes or a snapshot.
func (ds *directorySync) read(cursor *protocol.DirectoryCursor, projects []protocol.Project, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot) protocol.DirectoryChangesResponse {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	for i := range workspaces {
		workspaces[i].CheckoutStatus = nil
	}
	reconcile(ds, ds.projects, projects, func(p *protocol.Project) string { return p.ID }, (*structHasher).hashProject)
	reconcile(ds, ds.workspaces, workspaces, func(w *protocol.Workspace) string { return w.ID }, (*structHasher).hashWorkspace)
	reconcile(ds, ds.sessions, sessions, func(a *protocol.SessionSnapshot) string { return a.ID }, (*structHasher).hashSessionSnapshot)

	resp := protocol.DirectoryChangesResponse{
		Mode:   protocol.DirectoryModeChanges,
		Cursor: protocol.DirectoryCursor{Epoch: ds.epoch, Seq: ds.seq},
	}
	var after int64
	switch {
	case cursor == nil || cursor.Epoch == "":
		resp.Mode, resp.Reason = protocol.DirectoryModeSnapshot, protocol.DirectorySnapshotNoCursor
	case cursor.Epoch != ds.epoch:
		resp.Mode, resp.Reason = protocol.DirectoryModeSnapshot, protocol.DirectorySnapshotEpochChanged
	case cursor.Seq < ds.expiredSeq || cursor.Seq > ds.seq:
		resp.Mode, resp.Reason = protocol.DirectoryModeSnapshot, protocol.DirectorySnapshotCursorExpired
	default:
		after = cursor.Seq
	}
	snapshot := resp.Mode == protocol.DirectoryModeSnapshot
	resp.Projects, resp.RemovedProjects = ds.projects.after(after, snapshot)
	resp.Workspaces, resp.RemovedWorkspaces = ds.workspaces.after(after, snapshot)
	resp.Sessions, resp.RemovedSessions = ds.sessions.after(after, snapshot)
	return resp
}

// directoryChanges answers directory.changes from the live store and session manager.
func (d *Daemon) directoryChanges(req protocol.DirectoryChangesRequest) (protocol.DirectoryChangesResponse, error) {
	d.dirSyncOnce.Do(func() { d.dirSync = newDirectorySync() })
	d.dirSync.fetchMu.Lock()
	defer d.dirSync.fetchMu.Unlock()
	projects, err := d.store.ListProjects()
	if err != nil {
		return protocol.DirectoryChangesResponse{}, err
	}
	workspaces, err := d.store.ListWorkspaces(true)
	if err != nil {
		return protocol.DirectoryChangesResponse{}, err
	}
	sessions := d.sessions.List("", false)
	return d.dirSync.read(req.Cursor, projects, workspaces, sessions), nil
}
