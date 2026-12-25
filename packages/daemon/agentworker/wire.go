//go:build !js

// Package agentworker runs an agent's provider session in a detached process, so a turn outlives the daemon that started it.
//
// The worker (Run) hosts the provider adapter itself and records what it reports as a log of events. The daemon side (Host) starts workers, applies their events to the agent and tells them once a turn's outcome is stored. Everything a worker has not been told to forget stays in its log, so a daemon that connects later receives it from the start.
package agentworker

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireVersion is the version of the messages between a daemon and its workers. A daemon must keep reading the versions of the workers an older release may have left running.
const (
	wireVersion = 2
	// wireClaudeOnly workers run Claude and nothing else.
	wireClaudeOnly = 1
)

// Requests the daemon sends.
const (
	methodAttach     = "attach"
	methodStart      = "turn.start"
	methodCancel     = "turn.cancel"
	methodSettle     = "turn.settle"
	methodSteer      = "turn.steer"
	methodAnswer     = "answer"
	methodAck        = "ack"
	methodStop       = "background.stop"
	methodClose      = "session.close"
	methodExit       = "exit"
	methodEvents     = "events" // worker to daemon
	codeShuttingDown = -32001
)

type entryKind string

const (
	// Turn events; they stay in the log until the turn is settled.
	kindBegin     entryKind = "begin" // the harness started a turn on its own; waits for an answer
	kindReasoning entryKind = "reasoning"
	kindAssistant entryKind = "assistant"
	kindToolStart entryKind = "toolStart"
	kindToolEnd   entryKind = "toolUpdate"
	kindTodos     entryKind = "todos"
	kindNotice    entryKind = "notice"
	kindUsage     entryKind = "usage"
	kindObserved  entryKind = "usageObserved"
	kindInfo      entryKind = "sessionInfo"
	kindCommands  entryKind = "commands"
	kindDone      entryKind = "done"
	// Prompts; they stay in the log until they are answered. An ask without a turn belongs to work that outlived its turn.
	kindPermission entryKind = "permission"
	kindQuestion   entryKind = "question"
	kindAskCancel  entryKind = "askCancel"
	// Agent-scoped events; they stay in the log until the daemon acknowledges them.
	kindBackground entryKind = "background"
	kindSubagent   entryKind = "subagent"
	kindHarness    entryKind = "harness"
	// kindReplayed follows everything that happened before a daemon attached.
	kindReplayed entryKind = "replayed"
)

// entry is one event of a worker's log. Hot streaming text/tool fields live inline (96 bytes total)
// while infrequent payload fields live behind extra *entryExtra.
type entry struct {
	Seq    uint64
	Kind   entryKind
	TurnID string
	Text   string
	CallID string
	Tool   string
	extra  *entryExtra
}

type entryExtra struct {
	AskID      string
	Severity   string
	Status     protocol.ToolCallStatus
	Detail     *protocol.ToolCallDetail
	Todos      []protocol.TodoItem
	Usage      *protocol.AgentUsage
	Observed   *usage.Observation
	Info       *providers.SessionInfo
	Commands   []protocol.SlashCommand
	Result     *providers.TurnResult
	Err        *wireError
	Permission *protocol.AgentPermissionRequest
	Question   *protocol.AgentQuestionRequest
	Background []providers.BackgroundWorkInput
	Subagent   *providers.SubagentEvent
	Harness    []providers.HarnessProcess
}

type entryHotWire struct {
	Seq    uint64    `json:"seq"`
	Kind   entryKind `json:"kind"`
	TurnID string    `json:"turnId,omitempty"`
	Text   string    `json:"text,omitempty"`
	CallID string    `json:"callId,omitempty"`
	Tool   string    `json:"tool,omitempty"`
}

type entryFullWire struct {
	Seq        uint64                           `json:"seq"`
	Kind       entryKind                        `json:"kind"`
	TurnID     string                           `json:"turnId,omitempty"`
	AskID      string                           `json:"askId,omitempty"`
	Text       string                           `json:"text,omitempty"`
	Severity   string                           `json:"severity,omitempty"`
	CallID     string                           `json:"callId,omitempty"`
	Tool       string                           `json:"tool,omitempty"`
	Status     protocol.ToolCallStatus          `json:"status,omitempty"`
	Detail     *protocol.ToolCallDetail         `json:"detail,omitempty"`
	Todos      []protocol.TodoItem              `json:"todos,omitempty"`
	Usage      *protocol.AgentUsage             `json:"usage,omitempty"`
	Observed   *usage.Observation               `json:"observed,omitempty"`
	Info       *providers.SessionInfo           `json:"info,omitempty"`
	Commands   []protocol.SlashCommand          `json:"commands,omitempty"`
	Result     *providers.TurnResult            `json:"result,omitempty"`
	Err        *wireError                       `json:"err,omitempty"`
	Permission *protocol.AgentPermissionRequest `json:"permission,omitempty"`
	Question   *protocol.AgentQuestionRequest   `json:"question,omitempty"`
	Background []providers.BackgroundWorkInput  `json:"background,omitempty"`
	Subagent   *providers.SubagentEvent         `json:"subagent,omitempty"`
	Harness    []providers.HarnessProcess       `json:"harness,omitempty"`
}

func (e entry) MarshalJSON() ([]byte, error) {
	if e.extra == nil {
		return json.Marshal(entryHotWire{
			Seq:    e.Seq,
			Kind:   e.Kind,
			TurnID: e.TurnID,
			Text:   e.Text,
			CallID: e.CallID,
			Tool:   e.Tool,
		})
	}
	x := e.extra
	return json.Marshal(entryFullWire{
		Seq:        e.Seq,
		Kind:       e.Kind,
		TurnID:     e.TurnID,
		AskID:      x.AskID,
		Text:       e.Text,
		Severity:   x.Severity,
		CallID:     e.CallID,
		Tool:       e.Tool,
		Status:     x.Status,
		Detail:     x.Detail,
		Todos:      x.Todos,
		Usage:      x.Usage,
		Observed:   x.Observed,
		Info:       x.Info,
		Commands:   x.Commands,
		Result:     x.Result,
		Err:        x.Err,
		Permission: x.Permission,
		Question:   x.Question,
		Background: x.Background,
		Subagent:   x.Subagent,
		Harness:    x.Harness,
	})
}

func (e *entry) UnmarshalJSON(data []byte) error {
	var w entryFullWire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	e.Seq = w.Seq
	e.Kind = w.Kind
	e.TurnID = w.TurnID
	e.Text = w.Text
	e.CallID = w.CallID
	e.Tool = w.Tool
	if w.AskID != "" || w.Severity != "" || w.Status != "" || w.Detail != nil ||
		len(w.Todos) > 0 || w.Usage != nil || w.Observed != nil || w.Info != nil ||
		len(w.Commands) > 0 || w.Result != nil || w.Err != nil || w.Permission != nil ||
		w.Question != nil || len(w.Background) > 0 || w.Subagent != nil || len(w.Harness) > 0 {
		e.extra = &entryExtra{
			AskID:      w.AskID,
			Severity:   w.Severity,
			Status:     w.Status,
			Detail:     w.Detail,
			Todos:      w.Todos,
			Usage:      w.Usage,
			Observed:   w.Observed,
			Info:       w.Info,
			Commands:   w.Commands,
			Result:     w.Result,
			Err:        w.Err,
			Permission: w.Permission,
			Question:   w.Question,
			Background: w.Background,
			Subagent:   w.Subagent,
			Harness:    w.Harness,
		}
	} else {
		e.extra = nil
	}
	return nil
}

func (e *entry) askID() string {
	if e.extra == nil {
		return ""
	}
	return e.extra.AskID
}

func (e *entry) severity() string {
	if e.extra == nil {
		return ""
	}
	return e.extra.Severity
}

func (e *entry) status() protocol.ToolCallStatus {
	if e.extra == nil {
		return ""
	}
	return e.extra.Status
}

func (e *entry) detail() *protocol.ToolCallDetail {
	if e.extra == nil {
		return nil
	}
	return e.extra.Detail
}

func (e *entry) todos() []protocol.TodoItem {
	if e.extra == nil {
		return nil
	}
	return e.extra.Todos
}

func (e *entry) usageVal() *protocol.AgentUsage {
	if e.extra == nil {
		return nil
	}
	return e.extra.Usage
}

func (e *entry) observed() *usage.Observation {
	if e.extra == nil {
		return nil
	}
	return e.extra.Observed
}

func (e *entry) info() *providers.SessionInfo {
	if e.extra == nil {
		return nil
	}
	return e.extra.Info
}

func (e *entry) commands() []protocol.SlashCommand {
	if e.extra == nil {
		return nil
	}
	return e.extra.Commands
}

func (e *entry) result() *providers.TurnResult {
	if e.extra == nil {
		return nil
	}
	return e.extra.Result
}

func (e *entry) wireErr() *wireError {
	if e.extra == nil {
		return nil
	}
	return e.extra.Err
}

func (e *entry) permission() *protocol.AgentPermissionRequest {
	if e.extra == nil {
		return nil
	}
	return e.extra.Permission
}

func (e *entry) question() *protocol.AgentQuestionRequest {
	if e.extra == nil {
		return nil
	}
	return e.extra.Question
}

func (e *entry) background() []providers.BackgroundWorkInput {
	if e.extra == nil {
		return nil
	}
	return e.extra.Background
}

func (e *entry) subagent() *providers.SubagentEvent {
	if e.extra == nil {
		return nil
	}
	return e.extra.Subagent
}

func (e *entry) harness() []providers.HarnessProcess {
	if e.extra == nil {
		return nil
	}
	return e.extra.Harness
}

// agentScoped reports whether the entry leaves the log on acknowledgment rather than with a turn or an answer.
func (e entry) agentScoped() bool {
	switch e.Kind {
	case kindBackground, kindSubagent, kindHarness, kindReplayed:
		return true
	case kindAskCancel:
		return e.TurnID == ""
	}
	return false
}

// attachState describes a worker to the daemon that connects to it.
type attachState struct {
	Wire  int    `json:"wire"`
	Build string `json:"build"`
	PID   int    `json:"pid"`
	// Turns are the turns not settled yet, oldest first.
	Turns      []turnState                     `json:"turns,omitempty"`
	Background []providers.BackgroundWorkInput `json:"background,omitempty"`
	Subagents  []string                        `json:"subagents,omitempty"`
	Harness    []providers.HarnessProcess      `json:"harness,omitempty"`
	// IdleSince is when the last turn ended; zero while one runs, before the first one and from workers that do not say.
	IdleSince time.Time `json:"idleSince,omitzero"`
}

type turnState struct {
	ID         string `json:"id"`
	ProfileID  string `json:"profileId,omitempty"`
	Autonomous bool   `json:"autonomous,omitempty"`
}

type startParams struct {
	providers.Adapter
	Request      wireRequest `json:"request"`
	Compact      bool        `json:"compact,omitempty"`
	Instructions string      `json:"instructions,omitempty"`
}

type steerParams struct {
	TurnID string `json:"turnId"`
	Text   string `json:"text"`
}

type turnParams struct {
	TurnID string `json:"turnId"`
}

type ackParams struct {
	Seq uint64 `json:"seq"`
}

type stopParams struct {
	ItemID string `json:"itemId"`
}

// answerParams answers a permission request, a question or an autonomous turn's begin (AskID is then the turn's ID).
type answerParams struct {
	AskID      string                              `json:"askId"`
	Accepted   bool                                `json:"accepted,omitempty"`
	Permission *protocol.PermissionResponseRequest `json:"permission,omitempty"`
	Question   *protocol.QuestionAnswerRequest     `json:"question,omitempty"`
	Err        *wireError                          `json:"err,omitempty"`
}

// wireRequest is the part of a providers.TurnRequest that is data; the callbacks become log entries.
type wireRequest struct {
	AgentID        string                              `json:"agentId"`
	TurnID         string                              `json:"turnId"`
	Cwd            string                              `json:"cwd"`
	Prompt         string                              `json:"prompt"`
	Attachments    []protocol.AgentAttachment          `json:"attachments,omitempty"`
	Model          string                              `json:"model,omitempty"`
	Mode           string                              `json:"mode,omitempty"`
	ThinkingOption string                              `json:"thinkingOption,omitempty"`
	SystemPrompt   string                              `json:"systemPrompt,omitempty"`
	McpServers     map[string]protocol.McpServerConfig `json:"mcpServers,omitempty"`
	Env            map[string]string                   `json:"env,omitempty"`
	Resume         *protocol.AgentPersistenceHandle    `json:"resume,omitempty"`
	Options        map[string]any                      `json:"options,omitempty"`
	Launch         providers.LaunchOverride            `json:"launch"`
	LaunchEnv      map[string]string                   `json:"launchEnv,omitempty"`
	Wrap           []string                            `json:"wrap,omitempty"`
	// Steer marks a turn whose caller may send it messages while it runs.
	Steer bool `json:"steer,omitempty"`
	// NoQuestions marks a turn without anyone to answer questions.
	NoQuestions bool `json:"noQuestions,omitempty"`
}

func requestToWire(r providers.TurnRequest) wireRequest {
	return wireRequest{
		AgentID: r.AgentID, TurnID: r.TurnID, Cwd: r.Cwd, Prompt: r.Prompt, Attachments: r.Attachments,
		Model: r.Model, Mode: r.Mode, ThinkingOption: r.ThinkingOption, SystemPrompt: r.SystemPrompt,
		McpServers: r.McpServers, Env: r.Env, Resume: r.Resume, Options: r.Options, Launch: r.Launch,
		LaunchEnv: r.LaunchEnv, Wrap: r.Wrap, Steer: r.SteerCh != nil, NoQuestions: r.AskQuestion == nil,
	}
}

func (r wireRequest) request() providers.TurnRequest {
	return providers.TurnRequest{
		AgentID: r.AgentID, TurnID: r.TurnID, Cwd: r.Cwd, Prompt: r.Prompt, Attachments: r.Attachments,
		Model: r.Model, Mode: r.Mode, ThinkingOption: r.ThinkingOption, SystemPrompt: r.SystemPrompt,
		McpServers: r.McpServers, Env: r.Env, Resume: r.Resume, Options: r.Options, Launch: r.Launch,
		LaunchEnv: r.LaunchEnv, Wrap: r.Wrap,
	}
}

// wireError keeps the kinds of error the agent manager tells apart.
type wireError struct {
	Kind    string    `json:"kind,omitempty"`
	Message string    `json:"message"`
	ResetAt time.Time `json:"resetAt,omitzero"`
}

func errorToWire(err error) *wireError {
	if err == nil {
		return nil
	}
	w := &wireError{Message: err.Error()}
	var limit *providers.UsageLimitError
	var full *providers.ContextWindowExceededError
	switch {
	case errors.Is(err, context.Canceled):
		w.Kind = "canceled"
	case errors.As(err, &limit):
		w.Kind, w.Message, w.ResetAt = "usageLimit", limit.Message, limit.ResetAt
	case errors.As(err, &full):
		w.Kind, w.Message = "contextWindow", full.Message
	case errors.Is(err, providers.ErrCompactionUnsupported):
		w.Kind = "compactionUnsupported"
	}
	return w
}

func (w *wireError) error() error {
	if w == nil {
		return nil
	}
	switch w.Kind {
	case "canceled":
		return context.Canceled
	case "usageLimit":
		return &providers.UsageLimitError{Message: w.Message, ResetAt: w.ResetAt}
	case "contextWindow":
		return &providers.ContextWindowExceededError{Message: w.Message}
	case "compactionUnsupported":
		return providers.ErrCompactionUnsupported
	}
	return errors.New(w.Message)
}

func decode[T any](raw json.RawMessage) (T, error) {
	var v T
	err := json.Unmarshal(raw, &v)
	return v, err
}
