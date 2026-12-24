package gitview

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"
)

// rebaseRoot is the sentinel base meaning `git rebase -i --root`, including
// the repository's root commit in the interactive rebase list.
const rebaseRoot = "--root"

// RebaseAction is what an interactive rebase does with a commit.
type RebaseAction int

const (
	RebasePick RebaseAction = iota
	RebaseReword
	RebaseEdit
	RebaseSquash
	RebaseFixup
	RebaseDrop
)

// RebaseCommit is one commit of an interactive rebase and what to do with
// it. Message replaces a reworded or squashed commit's message.
type RebaseCommit struct {
	Commit  Commit
	Action  RebaseAction
	Message string
}

// RebaseCommits lists the commits from base to HEAD, oldest first, that an
// interactive rebase would edit. Pass rebaseRoot to include the root commit.
func (g Git) RebaseCommits(path, base string) ([]Commit, error) {
	revRange := base + "..HEAD"
	if base == rebaseRoot {
		revRange = "HEAD"
	}
	out, err := g.output(historyTimeout, path, "--no-optional-locks", "log", "--reverse", "-z",
		"--pretty=format:"+commitFormat, revRange)
	if err != nil {
		return nil, err
	}
	return parseCommits(string(out)), nil
}

// InteractiveRebase replays commits oldest first as their actions say,
// starting from base (or --root when base == rebaseRoot).
func (g Git) InteractiveRebase(path, base string, commits []RebaseCommit, autostash bool) error {
	if len(commits) == 0 {
		return errors.New("no commits to rebase")
	}
	var todo strings.Builder
	// editorMsgs maps each sequential GIT_EDITOR invocation (1-based) to an
	// optional replacement message; empty string leaves Git's default message.
	var editorMsgs []string
	for i := 0; i < len(commits); i++ {
		rc := commits[i]
		action := "pick"
		switch rc.Action {
		case RebaseReword:
			action = "reword"
			msg := rc.Message
			if strings.TrimSpace(msg) == "" {
				msg = fullMessage(rc.Commit)
			}
			editorMsgs = append(editorMsgs, strings.TrimRight(msg, "\n"))
		case RebaseEdit:
			action = "edit"
		case RebaseSquash:
			if i == 0 {
				return errors.New("the first commit cannot be squashed")
			}
			action = "squash"
		case RebaseFixup:
			if i == 0 {
				return errors.New("the first commit cannot be fixed up")
			}
			action = "fixup"
		case RebaseDrop:
			action = "drop"
		}
		todo.WriteString(action + " " + rc.Commit.Hash + " " + strings.ReplaceAll(rc.Commit.Subject, "\n", " ") + "\n")

		// When a chain of squash/fixup rows ends and contains at least one
		// squash, Git opens GIT_EDITOR once for the combined message.
		if rc.Action == RebaseSquash || rc.Action == RebaseFixup {
			isEnd := i+1 >= len(commits) || (commits[i+1].Action != RebaseSquash && commits[i+1].Action != RebaseFixup)
			if isEnd {
				hasSquash := false
				customMsg := ""
				for j := i; j >= 0 && (commits[j].Action == RebaseSquash || commits[j].Action == RebaseFixup); j-- {
					if commits[j].Action == RebaseSquash {
						hasSquash = true
						if customMsg == "" {
							trimmed := strings.TrimSpace(commits[j].Message)
							if trimmed != "" && trimmed != strings.TrimSpace(fullMessage(commits[j].Commit)) {
								customMsg = strings.TrimRight(commits[j].Message, "\n")
							}
						}
					}
				}
				if hasSquash {
					editorMsgs = append(editorMsgs, customMsg)
				}
			}
		}
	}
	// The editor scripts run on the host, where git runs them with sh, as
	// Git for Windows does too.
	dir, err := file(g, func(ctx context.Context, h host.Host) (string, error) { return h.MkdirTemp(ctx, "onegit-rebase-*") })
	if err != nil {
		return err
	}
	defer g.removeAll(dir)
	goos := g.os()
	shPath := func(name string) string { return shellQuote(host.ToSlash(goos, name)) }
	todoPath := host.Join(goos, dir, "todo")
	if err := g.writeFile(todoPath, []byte(todo.String()), 0o600); err != nil {
		return err
	}
	sequence := host.Join(goos, dir, "sequence.sh")
	sequenceBody := "#!/bin/sh\ncat " + shPath(todoPath) + " > \"$1\"\n"
	if err := g.writeFile(sequence, []byte(sequenceBody), 0o700); err != nil {
		return err
	}
	stepFile := host.Join(goos, dir, "step")
	editor := host.Join(goos, dir, "editor.sh")
	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	script.WriteString("n=$(cat " + shPath(stepFile) + " 2>/dev/null || echo 0)\n")
	script.WriteString("n=$((n + 1))\n")
	script.WriteString("echo \"$n\" > " + shPath(stepFile) + "\n")
	script.WriteString("case \"$n\" in\n")
	for idx, msg := range editorMsgs {
		if msg == "" {
			continue
		}
		msgFile := host.Join(goos, dir, fmt.Sprintf("msg-%d.txt", idx+1))
		if err := g.writeFile(msgFile, []byte(msg+"\n"), 0o600); err != nil {
			return err
		}
		script.WriteString(fmt.Sprintf("%d)\ncat %s > \"$1\"\n;;\n", idx+1, shPath(msgFile)))
	}
	script.WriteString("esac\n")
	if err := g.writeFile(editor, []byte(script.String()), 0o700); err != nil {
		return err
	}
	env := []string{
		"GIT_SEQUENCE_EDITOR=sh " + shPath(sequence),
		"GIT_EDITOR=sh " + shPath(editor),
	}
	args := []string{"rebase", "--interactive", "--no-autostash"}
	if autostash {
		args[2] = "--autostash"
	}
	if base == rebaseRoot {
		args = append(args, "--root")
	} else {
		args = append(args, base)
	}
	_, err = g.withEnv(env...).runFor(networkTimeout, path, args...)
	return err
}

// fullMessage is a commit's subject and body, with the body when it has one.
func fullMessage(c Commit) string {
	if c.Body == "" {
		return c.Subject
	}
	return c.Subject + "\n\n" + c.Body
}

// shellQuote quotes s for a POSIX shell, including as a case pattern.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
