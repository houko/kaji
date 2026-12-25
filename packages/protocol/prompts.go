package protocol

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Saved prompts (Alma prompt apps, Amp's editable built-in prompts): named, reusable prompt templates with typed fields that a person picks in the composer, a session sends by name, the CLI runs and a repository ships. The daemon keeps its own library, reads a repository's prompts from its checkout and embeds the built-in ones; it renders every prompt so the composer, MCP and the CLI agree.
const (
	MsgPromptListReq    = "prompt.list.request"
	MsgPromptListResp   = "prompt.list.response"
	MsgPromptUpsertReq  = "prompt.upsert.request"
	MsgPromptUpsertResp = "prompt.upsert.response"
	MsgPromptDeleteReq  = "prompt.delete.request"
	MsgPromptDeleteResp = "prompt.delete.response"
	MsgPromptRenderReq  = "prompt.render.request"
	MsgPromptRenderResp = "prompt.render.response"
	MsgPromptRunReq     = "prompt.run.request"
	MsgPromptRunResp    = "prompt.run.response"
	// MsgPromptsChangedEvent tells clients the daemon's prompt library changed, so they list it again; it carries no payload.
	MsgPromptsChangedEvent = "prompt.changed"
)

// PromptScope is where a saved prompt comes from. Resolving a name prefers the repository's prompt, then the daemon's, then the built-in one.
type PromptScope string

const (
	PromptScopeRepo    PromptScope = "repo"
	PromptScopeDaemon  PromptScope = "daemon"
	PromptScopeBuiltin PromptScope = "builtin"
)

// PromptFieldType is how a prompt field is entered.
type PromptFieldType string

const (
	PromptFieldText      PromptFieldType = "text"
	PromptFieldMultiline PromptFieldType = "multiline"
	PromptFieldSelect    PromptFieldType = "select"
	PromptFieldBool      PromptFieldType = "bool"
	PromptFieldNumber    PromptFieldType = "number"
)

// PromptFieldTypes lists the field types in the order the editor offers them.
var PromptFieldTypes = []PromptFieldType{PromptFieldText, PromptFieldMultiline, PromptFieldSelect, PromptFieldBool, PromptFieldNumber}

const (
	// PromptBodyMaxChars caps a prompt's template and its rendered text.
	PromptBodyMaxChars = 10_000
	// PromptFieldsMax caps how many fields one prompt declares.
	PromptFieldsMax = 20
)

// Built-in template variables every prompt can use besides its own fields.
const (
	PromptVarBranch    = "branch"
	PromptVarBase      = "base"
	PromptVarMergeBase = "merge_base"
	PromptVarWorkspace = "workspace"
	PromptVarCwd       = "cwd"
	PromptVarPRURL     = "pr_url"
	PromptVarDiffFiles = "diff_files"
	PromptVarSelection = "selection"
)

// PromptVariables lists the built-in template variables; a field may not take one of these names.
var PromptVariables = []string{PromptVarBranch, PromptVarBase, PromptVarMergeBase, PromptVarWorkspace, PromptVarCwd, PromptVarPRURL, PromptVarDiffFiles, PromptVarSelection}

// PromptField is one value a prompt asks for before it renders, referenced in the body as {{Name}}. A bool field renders as true or false and is false for {{#if}}; any other empty field renders as an empty string.
type PromptField struct {
	Name     string          `json:"name" yaml:"name"`
	Label    string          `json:"label,omitempty" yaml:"label,omitempty"`
	Type     PromptFieldType `json:"type,omitempty" yaml:"type,omitempty"`
	Options  []string        `json:"options,omitempty" yaml:"options,omitempty"`
	Default  string          `json:"default,omitempty" yaml:"default,omitempty"`
	Required bool            `json:"required,omitempty" yaml:"required,omitempty"`
}

// EffectiveType is the field's type, text when unset.
func (f PromptField) EffectiveType() PromptFieldType {
	if f.Type == "" {
		return PromptFieldText
	}
	return f.Type
}

// DisplayLabel is the field's label, its name when unset.
func (f PromptField) DisplayLabel() string {
	if strings.TrimSpace(f.Label) != "" {
		return f.Label
	}
	return f.Name
}

// PromptRunSettings are the optional agent settings a prompt starts a new session with; empty ones keep the caller's choice.
type PromptRunSettings struct {
	Provider         string `json:"provider,omitempty" yaml:"provider,omitempty"`
	Model            string `json:"model,omitempty" yaml:"model,omitempty"`
	ThinkingOptionID string `json:"thinkingOptionId,omitempty" yaml:"thinkingOptionId,omitempty"`
	ModeID           string `json:"modeId,omitempty" yaml:"modeId,omitempty"`
}

// IsZero reports whether no setting is set.
func (s PromptRunSettings) IsZero() bool { return s == PromptRunSettings{} }

// SavedPrompt is a named prompt template. Name is its handle (unique per scope; see ValidatePromptName); Body is a Handlebars template of at most PromptBodyMaxChars with {{field}} placeholders, the PromptVariables and {{#if field}}…{{else}}…{{/if}} blocks.
type SavedPrompt struct {
	ID          string        `json:"id,omitempty"`
	Name        string        `json:"name"`
	Title       string        `json:"title,omitempty"`
	Description string        `json:"description,omitempty"`
	Body        string        `json:"body"`
	Fields      []PromptField `json:"fields,omitempty"`
	PromptRunSettings
	Scope PromptScope `json:"scope,omitempty"`
	// Source is the file a repository prompt was read from, relative to the checkout.
	Source string `json:"source,omitempty"`
	// Shadows lists the lower scopes whose prompt of the same name this one hides; a daemon prompt that shadows a built-in one is that built-in's edited copy, and deleting it resets the built-in.
	Shadows   []PromptScope `json:"shadows,omitempty"`
	UpdatedAt time.Time     `json:"updatedAt,omitzero"`
}

// DisplayTitle is the prompt's title, its name when unset.
func (p SavedPrompt) DisplayTitle() string {
	if strings.TrimSpace(p.Title) != "" {
		return p.Title
	}
	return p.Name
}

// ShadowsBuiltin reports whether this prompt hides the built-in prompt of the same name.
func (p SavedPrompt) ShadowsBuiltin() bool { return slices.Contains(p.Shadows, PromptScopeBuiltin) }

// Editable reports whether the daemon's library can change this prompt: a daemon prompt, or a built-in one, which an edit copies into the library. Repository prompts are changed in their files.
func (p SavedPrompt) Editable() bool { return p.Scope != PromptScopeRepo }

var promptNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// promptFieldNameRe is a Handlebars identifier, so {{name}} resolves the field.
var promptFieldNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,47}$`)

// promptReservedNames are identifiers Handlebars resolves before a field of the same name: the stock helpers, the context keyword and the literals, so {{if}} or {{true}} could never render the field.
var promptReservedNames = []string{"if", "unless", "with", "each", "log", "lookup", "equal", "else", "this", "true", "false", "null", "undefined"}

// ValidatePromptName reports whether name is a prompt handle: lowercase letters, digits and dashes, starting with a letter or digit, at most 48 characters.
func ValidatePromptName(name string) error {
	if !promptNameRe.MatchString(name) {
		return fmt.Errorf("invalid prompt name %q: use lowercase letters, digits and dashes, starting with a letter or digit, at most 48 characters", name)
	}
	return nil
}

// Validate checks the prompt's name, body size and fields.
func (p SavedPrompt) Validate() error {
	if err := ValidatePromptName(p.Name); err != nil {
		return err
	}
	if strings.TrimSpace(p.Body) == "" {
		return errors.New("prompt body is empty")
	}
	if n := utf8.RuneCountInString(p.Body); n > PromptBodyMaxChars {
		return fmt.Errorf("prompt body has %d characters, more than %d", n, PromptBodyMaxChars)
	}
	if len(p.Fields) > PromptFieldsMax {
		return fmt.Errorf("prompt declares %d fields, more than %d", len(p.Fields), PromptFieldsMax)
	}
	seen := map[string]bool{}
	for _, f := range p.Fields {
		if !promptFieldNameRe.MatchString(f.Name) {
			return fmt.Errorf("invalid field name %q: use letters, digits and underscores, starting with a letter or underscore", f.Name)
		}
		if slices.Contains(PromptVariables, f.Name) {
			return fmt.Errorf("field %q has the name of a built-in variable", f.Name)
		}
		if slices.Contains(promptReservedNames, f.Name) {
			return fmt.Errorf("field %q has a name the template language reserves", f.Name)
		}
		if seen[f.Name] {
			return fmt.Errorf("field %q is declared twice", f.Name)
		}
		seen[f.Name] = true
		switch f.EffectiveType() {
		case PromptFieldText, PromptFieldMultiline, PromptFieldBool, PromptFieldNumber:
		case PromptFieldSelect:
			if len(f.Options) == 0 {
				return fmt.Errorf("select field %q has no options", f.Name)
			}
		default:
			return fmt.Errorf("field %q has unknown type %q", f.Name, f.Type)
		}
	}
	return nil
}

// PromptListRequest lists the prompts a workspace can use: its repository's, the daemon's and the built-in ones. Without a workspace it lists the daemon's and the built-in ones.
type PromptListRequest struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
}

// PromptListResponse holds the resolved prompts sorted by name, one per name, each with the scopes it shadows. RepoError reports a repository prompt file that could not be read; the other prompts are still listed.
type PromptListResponse struct {
	Prompts   []SavedPrompt `json:"prompts"`
	RepoError string        `json:"repoError,omitempty"`
}

// PromptUpsertRequest saves a prompt in the daemon's library, replacing the one of the same name; saving a built-in prompt's name stores an edited copy that shadows it.
type PromptUpsertRequest struct {
	Prompt SavedPrompt `json:"prompt"`
}

// PromptUpsertResponse returns the saved prompt.
type PromptUpsertResponse struct {
	Prompt SavedPrompt `json:"prompt"`
}

// PromptDeleteRequest deletes the daemon library's prompt of that name; for an edited built-in prompt this resets it to the default.
type PromptDeleteRequest struct {
	Name string `json:"name"`
}

// PromptRenderRequest renders a prompt for a workspace with the given field values; Selection fills {{selection}}.
type PromptRenderRequest struct {
	Name        string            `json:"name"`
	WorkspaceID string            `json:"workspaceId,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
	Selection   string            `json:"selection,omitempty"`
}

// PromptRenderResponse is a rendered prompt and the agent settings it carries.
type PromptRenderResponse struct {
	Text     string            `json:"text"`
	Settings PromptRunSettings `json:"settings,omitzero"`
	Scope    PromptScope       `json:"scope,omitempty"`
}

// PromptRunRequest renders a prompt and sends it to the session SessionID, or with NewSession starts a session in WorkspaceID with the prompt's settings, falling back to Defaults and then the daemon's default provider. ActiveTurnBehavior is how a message to a running session is delivered (queue, steer or interrupt; empty queues).
type PromptRunRequest struct {
	Name               string            `json:"name"`
	SessionID          string            `json:"sessionId,omitempty"`
	WorkspaceID        string            `json:"workspaceId,omitempty"`
	NewSession         bool              `json:"newSession,omitempty"`
	Fields             map[string]string `json:"fields,omitempty"`
	Selection          string            `json:"selection,omitempty"`
	ActiveTurnBehavior string            `json:"activeTurnBehavior,omitempty"`
	Defaults           PromptRunSettings `json:"defaults,omitzero"`
	// ProfileID is the session profile a new session starts from, sent beside Defaults and like them not used when the prompt names its own provider.
	ProfileID string `json:"profileId,omitempty"`
}

// PromptRunResponse is the session that received the prompt and the text it got.
type PromptRunResponse struct {
	Session SessionSnapshot `json:"session"`
	Text    string          `json:"text"`
	// Created is set when the run started a new session.
	Created bool `json:"created,omitempty"`
}

// MissingPromptFieldsError lists the required fields a render did not get.
type MissingPromptFieldsError struct {
	Fields []string
}

func (e *MissingPromptFieldsError) Error() string {
	return "missing required prompt fields: " + strings.Join(e.Fields, ", ")
}
