//go:build !js

package autoreview

import (
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Outcome is what the deterministic classifier concluded about an action.
type Outcome int

const (
	// Allow means the action has clear safety evidence and runs without review.
	Allow Outcome = iota
	// Review means the classifier cannot vouch for the action and the model reviewer decides.
	Review
	// Ask means the action crosses a consent boundary (credentials, system paths, privilege escalation) that only the user may approve.
	Ask
)

// Verdict is the classifier's outcome with its reason. Reason is fixed host text, safe to log and to show the reviewer; Code is set for Ask verdicts and names the boundary for localized display.
type Verdict struct {
	Outcome Outcome
	Reason  string
	Code    string
}

// Host policy reasons. They never contain user data.
const (
	reasonReadOnly          = "read-only tool"
	reasonWorkspaceEdit     = "edit inside the workspace"
	reasonSafeCommand       = "read-only or test command"
	reasonNoPath            = "the request names no file path"
	reasonOutsideWorkspace  = "writes outside the workspace"
	reasonGitInternals      = "writes inside a .git directory"
	reasonAgentConfig       = "writes agent, editor or shell hook configuration that can grant tool permissions or run commands"
	reasonNetwork           = "sends data over the network"
	reasonUnknownTool       = "tool has no static policy"
	reasonCredential        = "touches a credential or key file"
	reasonSystemPath        = "writes a protected system path"
	reasonPrivilege         = "runs a command with elevated privileges"
	reasonUnparsed          = "the shell command could not be parsed"
	reasonTooLong           = "the shell command is too long to classify"
	reasonExpansion         = "the shell command uses expansions, globs or substitutions"
	reasonControlFlow       = "the shell command uses control flow or functions"
	reasonBackground        = "the shell command starts a background job"
	reasonEnvAssign         = "the shell command sets environment variables"
	reasonExplicitPath      = "runs a program by explicit path"
	reasonNotAllowlisted    = "command is not on the read-only allowlist"
	reasonGitExternal       = "git option can run external programs or change configuration"
	reasonGitWrite          = "git subcommand changes the repository or contacts a remote"
	reasonDeleteOutside     = "deletes files outside the workspace"
	reasonDeleteWorkspace   = "deletes the workspace root"
	reasonUnsafeOption      = "command option can write files or run programs"
	reasonRedirectOutside   = "redirects output outside the workspace"
	reasonOutsideWriteBuild = "build output goes outside the workspace"
)

// maxShellChars bounds the command text the classifier parses; longer commands go to the reviewer.
const maxShellChars = 8192

// Classify decides an action with the static policy. roots are the directories the agent may write (its working directory).
func Classify(a Action, roots []string) Verdict {
	switch a.Kind {
	case KindRead:
		for _, p := range a.Paths {
			if isCredentialPath(absPath(p, a.Cwd)) {
				return askVerdict(reasonCredential, protocol.AutoReviewCodeCredentialPath)
			}
		}
		return Verdict{Outcome: Allow, Reason: reasonReadOnly}
	case KindEdit:
		if len(a.Paths) == 0 {
			return Verdict{Outcome: Review, Reason: reasonNoPath}
		}
		resolvedRoots := resolveRoots(roots)
		worst := Verdict{Outcome: Allow, Reason: reasonWorkspaceEdit}
		for _, p := range a.Paths {
			abs := absPath(p, a.Cwd)
			worst = worse(worst, classifyWriteResolved(abs, resolvePath(abs), resolvedRoots, reasonOutsideWorkspace))
		}
		return worst
	case KindShell:
		return classifyShell(a.Command, a.Cwd, roots)
	case KindNetwork:
		return Verdict{Outcome: Review, Reason: reasonNetwork}
	}
	return Verdict{Outcome: Review, Reason: reasonUnknownTool}
}

// classifyWrite decides a write to an absolute path: credentials and system paths need the user, anything outside the roots, inside .git or in agent and editor configuration needs review.
func classifyWrite(p string, roots []string, outsideReason string) Verdict {
	if len(roots) == 1 && roots[0] != "" {
		cleanP := cleanPathFast(p)
		cleanRoot := cleanPathFast(roots[0])
		if realP, realRoot, ok := resolvePathWithinRoot(cleanP, cleanRoot); ok {
			var single [1]string
			single[0] = realRoot
			return classifyWriteResolved(cleanP, realP, single[:], outsideReason)
		}
		var single [1]string
		single[0] = resolvePath(cleanRoot)
		return classifyWriteResolved(cleanP, resolvePath(cleanP), single[:], outsideReason)
	}
	return classifyWriteResolved(p, resolvePath(p), resolveRoots(roots), outsideReason)
}

func classifyWriteResolved(p, real string, resolvedRoots []string, outsideReason string) Verdict {
	switch {
	case isCredentialPathResolved(p, real):
		return askVerdict(reasonCredential, protocol.AutoReviewCodeCredentialPath)
	case isProtectedSystemPathResolved(p, real):
		return askVerdict(reasonSystemPath, protocol.AutoReviewCodeSystemPath)
	case !insideResolvedRoots(real, resolvedRoots):
		return Verdict{Outcome: Review, Reason: outsideReason}
	case inGitDirResolved(real):
		return Verdict{Outcome: Review, Reason: reasonGitInternals}
	case isAgentConfigPathResolved(real, resolvedRoots):
		return Verdict{Outcome: Review, Reason: reasonAgentConfig}
	}
	return Verdict{Outcome: Allow, Reason: reasonWorkspaceEdit}
}

func inGitDir(p string) bool {
	return inGitDirResolved(resolvePath(p))
}

func inGitDirResolved(real string) bool {
	s := real
	if filepath.Separator != '/' {
		s = filepath.ToSlash(real)
	}
	for len(s) > 0 {
		var part string
		if i := strings.IndexByte(s, '/'); i >= 0 {
			part, s = s[:i], s[i+1:]
		} else {
			part, s = s, ""
		}
		if part == ".git" {
			return true
		}
	}
	return false
}

func askVerdict(reason, code string) Verdict {
	return Verdict{Outcome: Ask, Reason: reason, Code: code}
}

// worse keeps the more restrictive verdict, the first one on a tie.
func worse(a, b Verdict) Verdict {
	if b.Outcome > a.Outcome {
		return b
	}
	return a
}
