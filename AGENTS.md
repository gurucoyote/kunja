# AGENTS.md

Kronach is a small task tracker for two people: Go, SQLite, one HTTP API, a
server binary `khd` and a CLI binary `kh`. The design is in
`docs/design/tracker-server.md`; read it before changing behaviour.

The new CLI lives in `cmd/` and talks only to the HTTP API. The old Vikunja
client remains as reference under `api/`, `adapter/`, `internal/core`,
`internal/service` and `pkg/`. New features go into `internal/tracker` and
`internal/httpapi`.

## Layout

- `internal/tracker/`: storage and rules. State is derived by `DeriveState`
  after every mutation and is never accepted from a client.
- `internal/httpapi/`: routes, auth (session cookie or bearer token), JSON
  encoding, error-to-status mapping.
- `internal/serverconfig/`: YAML server configuration (`title`, `listen`,
  `database`, SMTP, CalDAV), shared per-user file plus `--config` per instance.
- `cmd/kronachd/`: server binary `khd`.
- `cmd/`: CLI binary `kh` and MCP tools on the HTTP API.
- `api/`, `adapter/`, `internal/core`, `internal/service`, `pkg/`: legacy
  Vikunja client, reference only.
- `scripts/build.sh`: builds `kh` and `khd` into the repo root.
- `scripts/check-all.sh`: the full check (gofmt, go fix, build, vet, test,
  race, staticcheck, govulncheck, licence check, build, live battery).
- `scripts/test-kronachd.sh`: live battery against the built `khd`.
- `scripts/third-party-notices.py`: generates/checks THIRD_PARTY_NOTICES.md.

## Build and check

    export GOTOOLCHAIN=auto
    scripts/check-all.sh

`go.mod` pins the full patch version (`go 1.27.5`); the installed toolchain is
older, so `GOTOOLCHAIN=auto` is required. `go test` alone is not done: the
live battery runs the built binary through setup, login, task lifecycle and
an unauthenticated request.

## Rules that must hold

- PATCH never moves state. Transitions go through `start`, `finish`, `reject`,
  `reopen`, `discard`.
- Every assignee of a task must sign off before it is accepted. A task with
  one assignee (own todo list) closes with one approval; a task with several
  assignees needs all of them. Owner is organizational and not an approver
  unless also assigned. No assignee: finish is rejected; a non-assignee
  cannot approve.
- Editing content of a finished or accepted task withdraws all approvals and
  puts it back to work. Changing owner touches no approvals. Changing the
  assignee list keeps approvals of remaining assignees and drops removed ones.
  Parent acceptance waits for all children to be closed.
- Passwords: PBKDF2-HMAC-SHA256 with random salt and parameters in the stored
  hash. Session and API tokens are stored only as SHA-256 hashes.
- Assignees live in `task_assignees` (many per task); old databases with
  `tasks.assignee_id` are migrated on Open.
- Error messages and everything on stdout/stderr are English.
- Dates are `YYYY-MM-DD`; timestamps are RFC3339.
- Export/import is a complete JSON dump (`format_version`, all tables, admin
  only) with an atomic validated replace. It contains password and token
  hashes; CLI exports use mode 0600. Never log or paste dump contents.
- Server runtime configuration comes from YAML (`~/.config/kronach/config.yaml`
  or `--config`), with flags overriding it; the instance `title` drives page
  titles, manifest and home-screen name.
- Never hardcode the old Vikunja base URL; configuration comes from flags,
  environment or config file.

## Tests

Tests are claims about behaviour. Every new test needs a red proof: it must
fail against the old source or a minimal sabotage of the production line, with
`-count=1`, and pass after restoring. A test that cannot be made to fail for
the right reason is not accepted. Keep the named examples and add table cases
or properties where a rule has boundaries.

## Licence

BSD-3-Clause (see LICENSE). NOTICE names the modules that need a notice;
THIRD_PARTY_NOTICES.md is generated from the module cache and checked in
`scripts/check-all.sh`. A module without a licence file fails the generator.

## Git

The remote is `origin` on GitHub, but pushing is a manual step: only when
Martin asks for it in that session, never as part of a session. Commit
atomically, one topic per commit, imperative subject under 72 characters.

## Sprache

- Code: identifiers, function names, flags, error messages, everything printed
  to stdout/stderr, and code comments are English.
- progress.txt and learnings.txt count as code documentation: English.
- Content stays German (README, design documents, notes, commit messages may
  be German) and uses real umlauts (ä, ö, ü, ß), never ae/oe/ue/ss.

## User Story Capture Helper

Trigger this workflow only when the user explicitly asks for a "user story",
"story card" or similar artifact; confirm intent if ambiguous. Collect
`As a ...`, `I want ...`, `So that ...`, acceptance criteria and metadata,
present the formatted story for approval, then append it to `user-stories.txt`
at the repo root (create if missing, separate entries with `---`, ISO-8601
timestamp plus agent name, never overwrite). Mention in the final message that
the story was captured.

## Blood Mirror Critic Helper

Activate only when the user explicitly asks for a harsh critique or "blood
mirror". Read the relevant code and design docs first, then report strictly as
1. Findings ordered by severity with file:line references, 2. Gaps/Risks,
3. Next Actions. Blunt and evidence-based; no fixes during the critique.

## Tickets

Tickets live with bd in `.beads/`, prefix `kronach`. Every bd call uses
`--no-daemon` (set in `.beads/config.yaml`). After a ticket change:

    bd export -o .beads/issues.jsonl --no-daemon
    git add .beads/issues.jsonl

and commit it with the change. Close with the flag: `bd close <id> -r "<reason>"`.
Remote git operations stay manual: no push unless Martin asks for it.
