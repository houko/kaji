//go:build !js

package review

import (
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type reviewerPromptInput struct {
	run    protocol.ReviewRun
	target protocol.SessionSnapshot
	// scope describes the changes to read and the git command that shows them.
	scope string
	// rendered is the review saved prompt rendered with the focus and changed files.
	rendered string
	checks   []protocol.ReviewCheck
	// readOnly is set when the reviewer runs in its provider's read-only mode; otherwise it is told not to edit.
	readOnly bool
}

// reviewerPrompt is a reviewer's first message: who it reviews and how to report, the review saved prompt, then the checks to apply.
func reviewerPrompt(in reviewerPromptInput) string {
	var b strings.Builder
	who := fmt.Sprintf("session %s", in.target.ID)
	if t := strings.TrimSpace(in.target.Title); t != "" {
		who = fmt.Sprintf("%q (session %s)", t, in.target.ID)
	}
	fmt.Fprintf(&b, "You are a code reviewer working separately from the session that made these changes, %s. Judge them as a fresh reader against the checks below.\n\n", who)
	fmt.Fprintf(&b, "Scope: %s.\n", in.scope)
	if !in.readOnly {
		b.WriteString("Only read: do not edit, create or delete files and do not run commands that change the checkout.\n")
	}
	b.WriteString("\n")
	b.WriteString(reportingRules(in.run.ID))
	b.WriteString("\n\n")
	b.WriteString(in.rendered)
	b.WriteString("\n\n")
	b.WriteString(checksSection(in.checks))
	return strings.TrimSpace(b.String())
}

// reportingRules tell the reviewer how findings and the verdict reach Kaji.
func reportingRules(reviewID string) string {
	return fmt.Sprintf("Record every finding with the add_review_note tool (reviewId %q): the file path relative to the repository root, the 1-based startLine and endLine of the lines it is about on the new side of the diff (side \"old\" for removed lines), the check it belongs to, a severity of info, warning or error (the check's when you leave it out), and a body that says what is wrong, why it matters and how to fix it. Write one note per problem, only about the changes in scope, and no style preferences. When you are done, call finish_review with a short summary and the verdict \"pass\" or \"changes_requested\". Do not ask for approval or hand the work back: finish_review ends the review.", reviewID)
}

// checksSection lists the checks with their severity, the files they cover and their criteria.
func checksSection(checks []protocol.ReviewCheck) string {
	if len(checks) == 0 {
		return "Checks: none of the repository's checks cover the changed files, so review them for correctness only."
	}
	var b strings.Builder
	b.WriteString("Checks:\n")
	for _, c := range checks {
		fmt.Fprintf(&b, "\n### %s (severity %s", c.Name, c.Severity)
		if len(c.Globs) > 0 {
			fmt.Fprintf(&b, ", files %s", strings.Join(c.Globs, ", "))
		}
		b.WriteString(")\n")
		if c.Description != "" {
			b.WriteString(c.Description)
			b.WriteString("\n\n")
		}
		b.WriteString(c.Body)
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

// attachedRequestPrompt is the queued message a running reviewer gets when another review request joins its run.
func attachedRequestPrompt(run protocol.ReviewRun, scope protocol.ReviewScope, added []protocol.ReviewCheck, focus string) string {
	var b strings.Builder
	b.WriteString("Another review request joined this review.")
	if scope != run.Scope {
		fmt.Fprintf(&b, " Also cover the scope %s.", scope)
	}
	if focus != "" {
		fmt.Fprintf(&b, " Focus: %s.", strings.TrimSuffix(focus, "."))
	}
	b.WriteString(" Add notes for anything new with add_review_note and call finish_review again with the verdict for the whole review.")
	if len(added) > 0 {
		b.WriteString("\n\n")
		b.WriteString(checksSection(added))
	}
	b.WriteString("\n\n")
	b.WriteString(reportingRules(run.ID))
	return b.String()
}

// findingsHeading opens the message that sends a review's findings to the reviewed session.
func findingsHeading(run protocol.ReviewRun, reviewer protocol.SessionSnapshot) string {
	verdict := "changes requested"
	if run.Verdict == protocol.ReviewVerdictPass {
		verdict = "pass"
	}
	var b strings.Builder
	name := "The review session"
	if t := strings.TrimSpace(reviewer.Title); t != "" {
		name = fmt.Sprintf("The review session %q", t)
	}
	fmt.Fprintf(&b, "%s reviewed your changes (%s): %d findings, verdict %s.", name, run.Scope, run.Findings.Total, verdict)
	if run.Summary != "" {
		b.WriteString("\n\n")
		b.WriteString(run.Summary)
	}
	b.WriteString("\n\nPlease address these review findings:")
	return b.String()
}
