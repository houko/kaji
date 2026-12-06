---
title: Review changes
description: Review the workspace's changes for bugs, edge cases and test gaps.
fields:
  - name: focus
    label: Focus
    type: text
---
Please review the current workspace changes for bugs, edge cases, and test gaps.{{#if focus}} Focus: {{focus}}{{/if}}
{{#if diff_files}}

Changed files:
{{diff_files}}
{{/if}}
