---
title: Ship to trunk
description: Commit, replay onto the base branch, test and push straight to it.
fields:
  - name: test_command
    label: Test command
    type: text
---
Ship the work on `{{branch}}` straight to `{{base}}`:

1. Record any pending work in commits with conventional commit messages.
2. Fetch, then replay the branch onto the latest `{{base}}`.
3. Run {{#if test_command}}`{{test_command}}`{{else}}the repository's usual tests{{/if}}. A failing test is acceptable only if the same test also fails on `{{base}}`; check that and report it.
4. Push the result to `{{base}}`. If the push is rejected as not a fast-forward, fetch, replay and push again, up to 3 times.

Stop and ask me if the replay hits a substantive conflict. Report the commits you pushed when you are done.
