---
title: Ship as pull request
description: Commit, push the branch and open a pull request.
---
Ship the work on `{{branch}}` as a pull request against `{{base}}`:

1. Record any pending work in commits with conventional commit messages.
2. Push `{{branch}}`.
3. {{#if pr_url}}A pull request is already open at {{pr_url}}; update its description if the changes call for it.{{else}}Open a pull request with the Kaji pull_request_create tool, filling in the repository's pull request template if it has one.{{/if}}

Report the pull request URL when you are done.
