//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

var ErrEmptyTask = errors.New("task produced no changes")

// ApplyTask copies the delta between two daemon checkpoints into a working tree without touching the real index. Git applies the complete patch or rejects it. Reverse validation handles a restart after applying but before recording completion.
func ApplyTask(ctx context.Context, cwd, base, result string) error {
	patch, err := os.CreateTemp("", "kaji-task-*.patch")
	if err != nil {
		return err
	}
	defer os.Remove(patch.Name())
	cmd := exec.CommandContext(ctx, "git", "diff", "--binary", "--no-ext-diff", "--no-textconv", "--no-renames", "--src-prefix=a/", "--dst-prefix=b/", base, result, "--")
	cmd.Dir, cmd.Env, cmd.Stdout = cwd, gitEnv(), patch
	err = cmd.Run()
	closeErr := patch.Close()
	if err != nil {
		return fmt.Errorf("export task: %w", err)
	}
	if closeErr != nil {
		return closeErr
	}
	info, err := os.Stat(patch.Name())
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return ErrEmptyTask
	}
	apply := func(flags ...string) error {
		args := append([]string{"apply", "--binary", "--whitespace=nowarn"}, flags...)
		_, err := runGit(ctx, cwd, append(args, patch.Name())...)
		return err
	}
	if err := apply("--check"); err != nil {
		if apply("--reverse", "--check") == nil {
			return nil
		}
		return fmt.Errorf("integration conflict: %s", strings.ReplaceAll(err.Error(), patch.Name(), "task"))
	}
	return apply()
}
