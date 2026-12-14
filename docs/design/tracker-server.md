# kunja tracker server - design

Status: decided 2026-12-14, implementation in progress.

## Why

kunja was a CLI client for Vikunja. The old instance is gone and Vikunja is
too feature-heavy for two people. The replacement is a small tracker server
with a clean API; CLI, web UI and MCP are separate clients of that API.

## Scope

In scope:

- users (two initially), shared workspace
- projects (flat list, archive flag)
- tasks with title, description, priority, due date, reminder date
- owner and assignee per task
- subtasks by parent_id (one level shown in the UI, storage is a tree)
- states: neu, in Arbeit, fertig, abgenommen, verworfen
- comments/event history per task
- REST API for web, CLI and MCP

Out of scope: kanban buckets, percent done, repeats, attachments, teams,
per-project permission levels, labels (maybe later), mail notifications.

## Roles

Every task has exactly one owner and one assignee. Their meaning:

- owner: who wants the task done (created it or is responsible for it)
- assignee: who does the work

Both are named in the list, so nobody has to open the task to see who is up.

## States

    neu -> in Arbeit -> fertig -> abgenommen
                    \-> verworfen

- neu: created, nobody started.
- in Arbeit: started (started_at set), no approval yet.
- fertig: at least one of owner/assignee declared "I am done", not both.
- abgenommen: both declared done. This is the closed state.
- verworfen: cancelled with a reason, from any state except abgenommen.

The state is computed, never set directly. A task is accepted when the set of
distinct approvers {owner_id, assignee_id} has approved it completely:

- different people: two approvals needed
- same person (owner == assignee): one approval is enough, otherwise the task
  could never close
- no assignee: the task cannot be accepted; the API rejects finish/reject with
  an error and the web UI requires an assignee at creation

Acceptance is not a separate review step. It is the result of both sides
reporting done. "Abgenommen" means "both have seen it and are satisfied", not
"someone else did the work".

## Transitions

| action   | allowed from        | effect                                            |
|----------|---------------------|---------------------------------------------------|
| start    | neu                 | started_at = now                                  |
| finish   | neu, in Arbeit, fertig | approve as current user; state recomputes      |
| reject   | fertig, abgenommen  | deletes all approvals, back to in Arbeit, reason required |
| reopen   | fertig, abgenommen, verworfen | deletes all approvals, back to in Arbeit |
| discard  | neu, in Arbeit, fertig | discarded_at = now, reason required            |

Content changes (title, description, due date, reminder, priority, parent,
project, owner, assignee) on a task in fertig or abgenommen delete all
approvals and return it to in Arbeit. A task that was changed after approval
must not stay accepted.

Changing owner or assignee does not delete approvals of users that stay in the
pair; approvals of users that leave the pair stop counting because the
required set is computed from the current pair. The change is recorded in the
event log.

Parent tasks cannot be accepted while any child is open (not abgenommen and not
verworfen). Checking a parent done is still allowed.

## Priorities

Three levels, stored as integers:

    1 = Hoch
    2 = Normal (default)
    3 = Niedrig

Note the direction: 1 is highest, unlike bd where 0 is highest. Sorting and
every display use the words, never bare numbers.

## Sorting

Within a view:

1. overdue (due_date < today)
2. reminder reached (remind_at <= today, not overdue)
3. priority (1 before 2 before 3)
4. due date (sooner first, empty last)
5. age (older first)

Priority never outranks a real date. This is a fixed rule, not a weighted
formula.

## API

All clients (web UI, CLI, MCP) use the same HTTP API. Auth: session cookie for
the browser, bearer token for CLI and MCP. Both resolve to a user id; every
endpoint works on the shared workspace.

    POST   /api/setup                 first admin only, works while no users exist
    POST   /api/login                 {email,password} -> cookie or token
    POST   /api/logout
    POST   /api/token                 long-lived token for CLI and MCP, shown once
    POST   /api/password              change own password
    GET    /api/me
    GET    /api/users
    POST   /api/users                 admin only {name,email,password,is_admin}
    POST   /api/users/{id}/password   self or admin
    GET    /api/projects
    POST   /api/projects              {title,description}
    PATCH  /api/projects/{id}
    GET    /api/tasks?view=mine|today|open|all&project=&parent=
    POST   /api/tasks                 {project_id,title,description,priority,due,remind,owner_id,assignee_id,parent_id}
    GET    /api/tasks/{id}
    PATCH  /api/tasks/{id}            content fields only, never state
    DELETE /api/tasks/{id}
    POST   /api/tasks/{id}/start
    POST   /api/tasks/{id}/finish     declare done as current user
    POST   /api/tasks/{id}/reject     {reason}
    POST   /api/tasks/{id}/reopen
    POST   /api/tasks/{id}/discard    {reason}
    GET    /api/tasks/{id}/events
    POST   /api/tasks/{id}/comments   {body}

State is only moved by the action endpoints. PATCH cannot set it, so a client
cannot produce an inconsistent task.

## Storage

SQLite, single file, pure Go driver (modernc.org/sqlite).

    users(id, email unique, name, password_hash, token_hash, created_at)
    projects(id, title, description, archived, created_at)
    tasks(id, project_id, parent_id, title, description, priority,
          owner_id, assignee_id, due_date, remind_at,
          started_at, discarded_at, created_at, updated_at)
    approvals(task_id, user_id, created_at, primary key(task_id,user_id))
    events(id, task_id, actor_id, kind, reason, created_at)

Dates are TEXT in ISO form (2026-12-14), timestamps RFC3339.

There is no per-project approval count. The approver set is the owner/assignee
pair; a configurable number would contradict that rule.

## Later

- web UI (server rendered, screenreader first)
- CLI commands on the new API
- MCP tools
- optional labels
