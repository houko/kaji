//go:build !js

package msp

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Item is one timeline item of a Muse session view (item/started, item/updated, item/completed).
type Item struct {
	ItemID         string   `json:"itemId"`
	Revision       int      `json:"revision"`
	ChildSessionID string   `json:"childSessionId,omitempty"`
	Role           string   `json:"role,omitempty"`
	Objective      string   `json:"objective,omitempty"`
	Message        string   `json:"message,omitempty"`
	EntryID        string   `json:"entryId,omitempty"`
	Kind           string   `json:"kind"`
	Status         string   `json:"status"`
	TurnID         *string  `json:"turnId,omitempty"`
	CommandID      string   `json:"commandId,omitempty"`
	RecordedAt     string   `json:"recordedAt,omitempty"`
	Text           string   `json:"text,omitempty"`
	DisplayText    string   `json:"displayText,omitempty"`
	Summary        []string `json:"summary,omitempty"`
	Tool           string   `json:"tool,omitempty"`
	Args           string   `json:"args,omitempty"`
	CallID         string   `json:"callId,omitempty"`
	CommandText    string   `json:"commandText,omitempty"`
	VisibleOutput  string   `json:"visibleOutput,omitempty"`
	ExitCode       *int     `json:"exitCode,omitempty"`
	FallbackText   string   `json:"fallbackText,omitempty"`
	FailureReason  string   `json:"failureReason,omitempty"`
	PatchRef       *struct {
		ID string `json:"id"`
	} `json:"patchRef,omitempty"`
	TokensBefore *float64 `json:"tokensBefore,omitempty"`
	// TokensAfter and Outcome settle a compaction item: compacted, noop, failed or cancelled.
	TokensAfter *float64 `json:"tokensAfter,omitempty"`
	Outcome     string   `json:"outcome,omitempty"`
}

// Delta appends streamed text to an in-progress item field: "text", "output" or "summary.<n>".
type Delta struct {
	ItemID string `json:"itemId"`
	Field  string `json:"field"`
	Delta  string `json:"delta"`
}

// Apply returns the item with the delta appended, or false when the field is unknown.
func (d Delta) Apply(it Item) (Item, bool) {
	field := d.Field
	if field == "" {
		field = "text"
	}
	switch {
	case field == "text":
		it.Text += d.Delta
	case field == "output":
		it.VisibleOutput += d.Delta
	case strings.HasPrefix(field, "summary."):
		var idx int
		if _, err := fmt.Sscanf(field, "summary.%d", &idx); err != nil || idx < 0 {
			return it, false
		}
		summary := append([]string(nil), it.Summary...)
		for len(summary) <= idx {
			summary = append(summary, "")
		}
		summary[idx] += d.Delta
		it.Summary = summary
	default:
		return it, false
	}
	return it, true
}

// ToolArgs are the arguments of the built-in Muse tools the timeline renders.
type ToolArgs struct {
	Objective string `json:"objective"`
	Role      string `json:"role"`
	Command   string `json:"command"`
	Path      string `json:"path"`
	Find      string `json:"find"`
	Replace   string `json:"replace"`
	Content   string `json:"content"`
	Query     string `json:"query"`
	Pattern   string `json:"pattern"`
	URL       string `json:"url"`
}

// ParseArgs decodes the item's JSON argument string.
func (it Item) ParseArgs() (ToolArgs, map[string]any, bool) {
	var args ToolArgs
	var raw map[string]any
	if it.Args == "" {
		return args, nil, true
	}
	if json.Unmarshal([]byte(it.Args), &args) != nil {
		return args, nil, false
	}
	_ = json.Unmarshal([]byte(it.Args), &raw)
	return args, raw, true
}

// Approval is a pending escalation (approval/requested, approval/updated).
type Approval struct {
	ApprovalID           string        `json:"approvalId"`
	CurrentRequirementID *Requirement  `json:"currentRequirementId,omitempty"`
	AvailableChoices     []Choice      `json:"availableChoices"`
	ToolName             string        `json:"toolName"`
	Subject              ApprovalTopic `json:"subject"`
}

// Requirement identifies the approval stage being decided.
type Requirement struct {
	ApprovalID  string `json:"approvalId"`
	SourceIndex *int   `json:"sourceIndex,omitempty"`
}

// Choice is one answer Muse offers for an approval.
type Choice struct {
	ChoiceID string `json:"choiceId"`
	Decision string `json:"decision"`
	Label    string `json:"label"`
	Scope    string `json:"scope"`
}

// ApprovalTopic is what an approval asks about.
type ApprovalTopic struct {
	Kind          string  `json:"kind"`
	Command       string  `json:"command"`
	Path          string  `json:"path"`
	Host          string  `json:"host"`
	WorkspaceRoot string  `json:"workspaceRoot,omitempty"`
	Stages        []Stage `json:"stages"`
}

// Stage is one command of a multi-stage shell approval.
type Stage struct {
	Position      int         `json:"position"`
	TotalStages   int         `json:"totalStages"`
	Argv          []string    `json:"argv"`
	RequirementID Requirement `json:"requirementId"`
	Resolution    struct {
		Kind string `json:"kind"`
	} `json:"resolution"`
}

// CurrentStage is the stage the approval currently asks about, if it has stages.
func (a Approval) CurrentStage() *Stage {
	if a.CurrentRequirementID == nil {
		return nil
	}
	for i := range a.Subject.Stages {
		s := a.Subject.Stages[i]
		if intPtrEqual(s.RequirementID.SourceIndex, a.CurrentRequirementID.SourceIndex) {
			return &a.Subject.Stages[i]
		}
	}
	return nil
}

func intPtrEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Question is a structured user-input request (userInput/requested).
type Question struct {
	UserInputID string `json:"userInputId"`
	ToolName    string `json:"toolName"`
	Questions   []struct {
		ID       string `json:"id"`
		Header   string `json:"header"`
		Question string `json:"question"`
		Options  []struct {
			Label       string `json:"label"`
			Description string `json:"description"`
		} `json:"options"`
		Selection struct {
			Mode          string `json:"mode"`
			MinSelections *int   `json:"minSelections,omitempty"`
			MaxSelections *int   `json:"maxSelections,omitempty"`
		} `json:"selection"`
	} `json:"questions"`
}

// SessionResult is the result of session/start and session/resume.
type SessionResult struct {
	Session struct {
		SessionID    string  `json:"sessionId"`
		ModelID      *string `json:"modelId"`
		ProviderID   *string `json:"providerId"`
		ApprovalMode *struct {
			Mode string `json:"mode"`
		} `json:"approvalMode,omitempty"`
	} `json:"session"`
	ViewCursor      string `json:"viewCursor"`
	PendingRequests []struct {
		Kind       string `json:"kind"`
		ApprovalID string `json:"approvalId,omitempty"`
	} `json:"pendingRequests"`
}

// Turn is the payload of turn/started and turn/completed.
type Turn struct {
	TurnID    string `json:"turnId"`
	CommandID string `json:"commandId,omitempty"`
	Terminal  string `json:"terminal,omitempty"`
	Error     *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// TodoList is the payload of session/todoListChanged.
type TodoList struct {
	ViewCursor string `json:"viewCursor"`
	Items      []struct {
		Text       string `json:"text"`
		Status     string `json:"status"`
		ActiveForm string `json:"activeForm,omitempty"`
	} `json:"items"`
}

// TokenUsage is the payload of session/tokenUsage.
type TokenUsage struct {
	Cumulative struct {
		PromptTokens    float64  `json:"promptTokens"`
		OutputTokens    float64  `json:"outputTokens"`
		CacheReadTokens *float64 `json:"cacheReadTokens,omitempty"`
		Cost            *struct {
			USD     float64 `json:"usd"`
			Partial bool    `json:"partial"`
		} `json:"cost,omitempty"`
	} `json:"cumulative"`
	Usage *struct {
		CachedTokens *float64 `json:"cachedTokens,omitempty"`
	} `json:"usage,omitempty"`
}

// ContextUsage is the payload of session/contextUsage.
type ContextUsage struct {
	UsedTokens   float64  `json:"usedTokens"`
	WindowTokens *float64 `json:"windowTokens,omitempty"`
}

// Output is a chunk of item/readOutput.
type Output struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
	EOF      bool   `json:"eof"`
}

// Patch is the structured edit an edit_file item's patchRef points to.
type Patch struct {
	Files []struct {
		Path  string `json:"path"`
		Hunks []struct {
			OldStart int      `json:"oldStart"`
			OldLines int      `json:"oldLines"`
			NewStart int      `json:"newStart"`
			NewLines int      `json:"newLines"`
			Lines    []string `json:"lines"`
		} `json:"hunks"`
	} `json:"files"`
}

// UnifiedDiff renders the patch as a unified diff.
func (p Patch) UnifiedDiff() string {
	var b strings.Builder
	for _, f := range p.Files {
		fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", f.Path, f.Path)
		for _, h := range f.Hunks {
			fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n%s\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines, strings.Join(h.Lines, "\n"))
		}
	}
	return b.String()
}

// Catalog is the result of model/list.
type Catalog struct {
	Models []struct {
		ModelID                string          `json:"modelId"`
		ProviderID             string          `json:"providerId"`
		DisplayLabel           string          `json:"displayLabel"`
		ContextLimit           *float64        `json:"contextLimit"`
		IsDefault              bool            `json:"isDefault"`
		DefaultReasoningEffort *string         `json:"defaultReasoningEffort,omitempty"`
		Variants               json.RawMessage `json:"variants,omitempty"`
	} `json:"models"`
}

// SessionList is a page of session/list.
type SessionList struct {
	NextCursor *string `json:"nextCursor"`
	Sessions   []struct {
		SessionID     string  `json:"sessionId"`
		WorkspaceRoot *string `json:"workspaceRoot"`
		Title         string  `json:"title,omitempty"`
		UpdatedAt     string  `json:"updatedAt"`
		ModelID       *string `json:"modelId"`
	} `json:"sessions"`
}

// Usage is the result of usage/read: the account's current and weekly quota windows.
type Usage struct {
	Usage *struct {
		ObservedAtMs float64 `json:"observedAtMs"`
		Tier         string  `json:"tier"`
		Window       struct {
			ResetsAtMs         float64 `json:"resetsAtMs"`
			UsedPercent        float64 `json:"usedPercent"`
			WindowDurationMins float64 `json:"windowDurationMins"`
		} `json:"window"`
		Weekly struct {
			ResetsAtMs  float64 `json:"resetsAtMs"`
			UsedPercent float64 `json:"usedPercent"`
		} `json:"weekly"`
	} `json:"usage,omitempty"`
}

// Efforts are the reasoning efforts MSP accepts on turn/start, without "none".
var Efforts = []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra"}

// IsEffort reports whether s is a reasoning effort MSP accepts.
func IsEffort(s string) bool {
	if s == "none" {
		return true
	}
	for _, e := range Efforts {
		if e == s {
			return true
		}
	}
	return false
}

// ModelVariants decodes a catalog model's reasoning effort variants; "unknown" or a malformed value yields none.
func ModelVariants(raw json.RawMessage) []string {
	var out []string
	if len(raw) == 0 || json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}
