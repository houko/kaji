# Agent Note: The Changes pane says what a change consists of

Status: implemented

## Problem

A change of 900 lines can be 60 lines of logic with their tests and a new lockfile. The pane showed the lines of each file and folded generated files away, but nothing said how much there is to think about before reading.

## Decision

A line above the changed files, and above a phone's list of them, gives the added and removed lines of code, tests, generated files and documents. A commit in the history has it too.

- **The kinds come from the rules that already order the files** (`diffrank`), now exported as `KindOf`, so the line and the importance order never disagree about a file. Entry points and interface files count as code.
- **Shown only when lines of at least two kinds changed**: for one kind it would repeat the file's own counts.
- **It counts all files of the scope**, also while "Hide tests" leaves some out of the list, since it describes the change and not the view.

## Alternatives considered

- **A tooltip on the counts**: a phone has none, and the pane shows no total to rest on.
- **A linguist port (`go-enry`)**: it would disagree with the order the pane already uses, and loads tables the app does not need for four kinds.
- **Mocks and fixtures as a fifth kind**: under a test folder they are tests here, as in the ordering.

## Consequences

- A file is one kind as a whole: a test inside a source file, as in Rust, counts as code.
- Files without lines, such as pictures, are not in the line.

## Verification

`TestKindOf` and `TestDiffKinds` cover the sorting and the sums. `TestKajiDiffFileOrdering` checks the four counts of a turn on a desktop and that a phone lists them.
