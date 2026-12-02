//go:build js || windows || ios || android

package shellenv

import (
	"log/slog"
	"time"
)

// Result reports what Apply did.
type Result struct {
	Applied     bool
	Skipped     string
	Attempt     string
	PathBefore  string
	PathAfter   string
	Duration    time.Duration
	Err         error
	ShellPath   string
	ChangedVars int
}

// NeedsResolve is false where apps inherit the user's environment (Windows) or have no login shell (mobile, web).
func NeedsResolve() bool { return false }

// Apply does nothing on platforms without a login shell to read.
func Apply(*slog.Logger) Result { return Result{Skipped: "unsupported-platform"} }
