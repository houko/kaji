# Changelog

## 0.1.0 - 2026-12-02

The first release of Kaji, a native Go and NSGo port of Paseo for running and supervising coding agents on your own machines.

- Agents for Claude Code, Codex, OpenCode, ACP providers, plugins and a built-in demo, with permission prompts, queued prompts, rewind and fork.
- Workspaces with chat, terminal, editor, diff review, git and pull requests, an in-app browser and scripts, side by side in split panes.
- Fleet and Kanban supervision, the parallel worktree Arena, Agent Bots, and task integrations for GitHub Issues, Linear and Jira.
- Local and remote hosts over Tailscale, SSH or the local network, pairing by QR code, and the `kaji` command line.

### Workspace shell

- Sidebar grouping by project or status with collapsible sections, multi-select with bulk archive, rename and archive-project actions, and a warning before archiving a worktree with unpushed commits.
- Each workspace keeps its own panes, editor tabs, unsaved edits and composer draft, restored after a restart.
- Command center file search, agent model, mode and thinking controls, archived workspace search and tab commands.
- An add-project flow with host-side folder search, GitHub repository search for cloning, new folders, and suggestions from your agent history.
- First-run onboarding, rebindable keyboard shortcuts, dark theme variants, new windows and remembered window bounds.
