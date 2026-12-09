# Plan: Clarify crash report for #482

- repo: acme/widget
- format: 1
- summary: Rewrite #482 into the bug template; label and acknowledge.

## a1: edit-body #482 (widget sync crashes)

- why: Original body is a one-line "it crashes"; repro steps and version info are in comments 2 and 5.

> ## Description
>
> `widget sync` panics when the config file contains an empty `[remotes]` table.
>
> ## Steps to reproduce
>
> 1. Create `~/.widget/config.toml`:
>    ```toml
>    [remotes]
>    ```
> 2. Run `widget sync`
>
> ## Actual
>
> ```
> panic: runtime error: index out of range [0] with length 0
> ```
>
> ## Environment
>
> - widget v2.4.1
> - macOS 15.2, also reproduced on Ubuntu 24.04 (comment 5)

## a2: add-labels #482 (widget sync crashes)

- why: Confirmed crash with a reliable repro.
- label: bug
- label: crash

## a3: comment #482 (widget sync crashes)

- why: Let the reporter know it's been triaged.

> Thanks for the report! I've consolidated the repro steps from the
> comments into the description above.
