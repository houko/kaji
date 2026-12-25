# Agent notes

Decision notes that outlive a session: why a change was made, what was given up and how it was shown to be right. The method, the format and which changes need a note are in [the write-notes-like-deepseek skill](../skills/write-notes-like-deepseek/SKILL.md).

- The path is the status: `{proposed|implemented|rejected|archived}/{feature|bug-fix|simplification|architecture|process|testing}/yyyy-mm-dd-topic.md`. Create a directory when its first note needs it.
- Notes are written in English. The repository is public, so they hold no local paths, accounts or customer data.
- There is no index: a note's place in the tree is its status. Search with `rg --hidden <keyword> .agents/notes`.
- `make verify-notes` checks the tree, the format and the seals of archived notes. `make archive-note NOTE=<path>` retires a note, and `make notes-board` writes a page to browse them all.
- A page under `docs/` says how something works for the people who use or run it; a note says why it was decided that way.
