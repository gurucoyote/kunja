# kronach tracker server - design

Status: decided 2026-12-14, implementation in progress.

## Why

kronach was a CLI client for Vikunja. The old instance is gone and Vikunja is
too feature-heavy for two people. The replacement is a small tracker server
with a clean API; CLI, web UI and MCP are separate clients of that API.

## Scope

In scope:

- users (two initially), shared workspace
- projects (flat list, archive flag)
- tasks with title, optional description, priority, due date, reminder date
- dashboard web UI as the main interface (mobile-friendly daily jour fix)
- optional email notifications for overdue and reminder-reached tasks
  (opt-in per task, off by default)
- owner (organizational) and one or more assignees per task
- subtasks by parent_id (one level shown in the UI, storage is a tree)
- states: neu, in Arbeit, fertig, abgenommen, verworfen
- comments/event history per task
- REST API for web, CLI and MCP

Out of scope: kanban buckets, percent done, repeats, attachments, teams,
per-project permission levels, labels (maybe later).

## Roles

Every task has exactly one owner and zero or more assignees.

- owner: who wants the task done (created it or is responsible for it). This
  is organizational and carries no sign-off.
- assignees: the people who do the work and the ones who must sign it off.
  There may be one (for example Martin's own todo list) or several (for
  example Martin and Pe).

Both are named in the list, so nobody has to open the task to see who is up.
Creating a task does not make the creator an approver unless the creator is
also in the assignee list.

## States

    neu -> in Arbeit -> fertig -> abgenommen
                    \-> verworfen

- neu: created, nobody started.
- in Arbeit: started (started_at set), no approval yet.
- fertig: at least one assignee declared "I am done", not all of them.
- abgenommen: all assignees declared done. This is the closed state.
- verworfen: cancelled with a reason, from any state except abgenommen.

The state is computed, never set directly. A task is accepted when the set of
distinct assignees has approved it completely:

- one assignee: one approval is enough (own todo list closes alone)
- several assignees: every assignee must approve; all of them are required,
  regardless of who created the task or who the owner is
- no assignee: the task cannot be accepted; the API rejects finish/reject with
  an error and the web UI requires an assignee at creation

Acceptance is not a separate review step. It is the result of all assignees
reporting done. "Abgenommen" means "everyone assigned has seen it and is
satisfied", not "someone else did the work".

## Transitions

| action   | allowed from        | effect                                            |
|----------|---------------------|---------------------------------------------------|
| start    | neu                 | started_at = now                                  |
| finish   | neu, in Arbeit, fertig | approve as current user (must be assignee); state recomputes |
| reject   | fertig, abgenommen  | deletes all approvals, back to in Arbeit, reason required |
| reopen   | fertig, abgenommen, verworfen | deletes all approvals, back to in Arbeit |
| discard  | neu, in Arbeit, fertig | discarded_at = now, reason required            |

Content changes (title, description, due date, reminder, priority, parent,
project) on a task in fertig or abgenommen delete all approvals and return it
to in Arbeit. A task that was changed after approval must not stay accepted.

Changing owner is organizational and does not touch approvals.

Changing the assignee list keeps approvals of users that stay in the list;
removed assignees' approvals are deleted and stop counting, new assignees must
approve. The state is recomputed from the remaining approvals: removing an
unapproved assignee can accept a task, adding an assignee can reopen the
sign-off. The change is recorded in the event log.

Parent tasks cannot be accepted while any child is open (not abgenommen and not
verworfen). Checking a parent done is still allowed.

## Email notifications

Email notification for overdue tasks (due_date < today) and tasks whose
reminder date is reached (remind_at <= today) is possible, but strictly
opt-in: no email goes out by default.

- The opt-in is a field on the task, not on the user:
  `tasks.notify_email` (boolean, default false / 0).
- A task with `notify_email = true` notifies its assignees (to the email
  address stored on the user); the owner does not get one unless also
  assigned. A task with `notify_email = false` sends nothing.
- Each task is notified at most once per trigger (overdue / reminder reached)
  so a daily run does not mail the same ticket again every day.
- SMTP settings live on the server (configuration, never in the database).
  Without SMTP configuration no mail is sent, even for tasks with the flag on.
- Clients set and change the flag with `POST /api/tasks` and
  `PATCH /api/tasks/{id}` (`notify_email`).

## Task content and display conventions

Every task has a required title and an optional description. The usage
convention follows our calendar: the title normally carries everything one
needs to know, the description holds extra details (addresses, URLs, notes).
Comments on tasks are rare; the description is the normal place for details.

In list and dashboard views:

- the title is always visible;
- a task with a non-empty description is visually unmistakable, with a
  marker that is not colour-only (for example an icon plus an accessible
  label such as "Details" for screenreaders);
- the description is not expanded inline in the overview; opening the task
  (or the detail view) shows it.

## Dashboard (main web UI)

The dashboard is the primary interface and the place for the daily jour fix.
It lists all current tasks (states neu and in Arbeit), sorted by the fixed
rule above: overdue, reminder reached, priority, due date, age.

- At the top a tab bar for projects: the first tab is "Alle" (all projects),
  followed by the existing active projects. Each tab shows the number of
  open/active tasks in it (states neu and in Arbeit). Selecting a tab filters
  the dashboard list; "Alle" shows the merged list in the same sort order.
- Simple and uncluttered, usable on phone and tablet as well as desktop.
- Installable as a home screen app: `/manifest.webmanifest` with
  `display: standalone`, generated PNG icons (192, 512, 180 apple-touch, 512
  maskable), Apple standalone meta tags and `theme-color`. App name and
  apple title are "Aufgaben", never the project name. The service worker
  caches only static assets, manifest and icons; it never caches API
  responses or HTML pages, so task state always comes from the server.
- Each row shows the title, the people involved, due/reminder date, priority
  and the description marker.
- "Fertig" can be triggered directly from the dashboard for the current
  user, without opening the task; the state updates in place. A task that
  still needs another assignee's sign-off stays visible as "fertig" until
  everyone approved, then leaves the dashboard.
- Quick add: a single "add task" row directly on the dashboard, with the
  title input and an optional priority selector (default Normal), so a task
  can be captured in one line without opening a form. The quick-add form has
  visible Projekt and Priorität selects; the project defaults to the last used
  project, the current project tab, or the only active project, and can be
  changed for that task. Details can be added later.
- Visual direction: calm, uncluttered, zen. Generous whitespace, clear
  hierarchy, subtle dividers and restrained colour. Normal-size readable
  typography for a sighted viewer (Pe); no oversized text, no loud colours
  and no accessibility gimmicks that fight the calm look.
- Screenreader navigation (VoiceOver on iPhone, and desktop screenreaders):
  semantic landmarks (header, nav, main), one h1, logical heading levels and
  list markup, DOM order matching the visual order. Project tabs are plain
  links in a labelled nav with aria-current, not a JavaScript tab widget.
  Each tab is exactly one element in the accessibility tree: a single link
  whose text is the project name and count, for example "Haushalt (5)".
  No nested buttons, no separate count element, no extra helper text; the
  label alone is enough because the UI is known to its daily user.
  Every task row is exactly one focusable element in the accessibility tree:
  one link or button whose accessible name is the task title plus only the
  essential status words (for example "Überfällig: <title>" or "<title>,
  wartet auf Pe"). No nested buttons, no separate title and action elements
  in the row; this keeps linear navigation fast. Activating the row opens
  the task action menu (Fertig, Bearbeiten, optional Löschen, Details). A
  double click or double tap, or the menu entry "Details", opens the task
  detail view; for screenreaders the "Details" menu entry is the reliable
  path. Dynamic changes are announced through one polite status region;
  native HTML controls are used instead of custom ARIA widgets.
- The task list has a stable heading (for example "Aufgaben") above it so a
  screenreader user can jump back to the list with heading navigation.
- The action menu is row-local DOM created under the activated row, not one
  shared tray moved around the document (moving a menu in the DOM proved
  unreliable in iPhone VoiceOver). Only one row menu is open at a time.
  Opening moves focus to the first action; closing returns focus to the row
  trigger. The whole row is the trigger; a separate per-row "more actions"
  button was tried in prior art and worked worse on iPhone.
- Editing forms (quick add, inline edit, detail edit) use explicit Save and
  Cancel controls and never save on blur; blur-save loses edits when mobile
  focus moves. The quick-add input and button get a comfortable height and
  16px font on iOS so focus is easy and iOS does not zoom on focus.
- Without JavaScript the same row activation falls back to a normal page
  request that shows the actions (or the detail view); the core flow must
  not depend on the in-place tray.
- Ergonomics and UX matter: comfortable touch targets, no hover-only
  controls, keyboard and screenreader operable, works without JavaScript if
  possible (server rendered), and no confirmation dialog for the common
  finish action. The dashboard is server-rendered so tasks changed via CLI
  or agent show up on reload; no client-side state that can go stale.

## Information design

The dashboard is a decision and action surface, not a data dump. It answers
three questions at a glance: what is urgent, who is involved, and what can I
do right now. Everything else is detail on demand.

Principles:

- Exception first: overdue and reminder-reached tasks are visually and
  verbally distinct (label plus restrained accent, never colour alone).
- Suppress defaults: normal priority, absent due/remind dates, empty
  descriptions and empty comments are not shown as noise. High and Low
  priority are shown as words; Normal is omitted unless in the detail view.
- Progressive disclosure: the dashboard row carries title, assignees,
  due/reminder, priority when non-default, description marker and the finish
  action. Description text, comments, event history, owner, notify flag,
  parent and timestamps live in the task detail view.
- Consistency: one row layout everywhere; the same field always appears in
  the same place and with the same wording. In the "Alle" view the project
  name is shown as a small secondary label; inside a single project tab it is
  omitted.
- Scannability: one primary line per task (the title), one secondary meta
  line, one action area. On narrow screens the action stacks below the meta
  line instead of shrinking. No nested cards, no shadows fighting for
  attention, no badges for every field.
- Relative time for decisions, exact date in detail: "überfällig",
  "heute", "morgen" near the decision, with the date still present in the
  meta line or detail so nothing is ambiguous.
- Sign-off visibility: for a task with several assignees, show who has
  already approved and who is still missing, in words (for example "wartet
  auf Pe"), not as an icon-only state.
- Empty and loading states: an empty list says plainly that nothing is open
  and points to the quick-add row. The quick-add row is the first focusable
  control after the project navigation so a new task takes one Tab and one
  Enter.
- Feedback: every action produces a short polite status message naming the
  task ("Fertig: <title>", "Wartet auf Pe: <title>"). No modal confirmation
  for finish. The list updates in place or by a normal reload; server state
  is the source of truth.

Layout, top to bottom:

1. A slim header with the app name and the current context (for example
   "Alle Projekte" or the active project name).
2. Project navigation: "Alle" plus active projects, each with its active
   task count in the link text.
3. Quick-add row: title field, optional priority selector, add button.
4. The task list in the fixed sort order. Each task row is one element:
   one link/button labelled with the title and only the essential status
   words; the visual row may still show a quiet meta line (assignees,
   due/reminder, priority when non-default, description marker, project in
   "Alle") as presentation, but it adds no extra interactive elements.
   Activating the row opens the action menu: Fertig, Bearbeiten, optional
   Löschen, Details. The detail page holds description, priority, dates,
   assignees, owner, notify flag, parent, comments and the full action set
   (including assign and close).
5. Nothing below the list except an optional short footer; no persistent
   overlays, no sticky bars that cover focus on small screens.

Task detail view:

- Full title as the page h1, description, comments, and all metadata
  (project, owner, assignees, priority, due, remind, notify_email, parent).
- Actions appropriate to the state (start, finish, reject, reopen, discard,
  edit) with the same wording as the dashboard.
- A normal back link to the dashboard; the browser back button must work.
  The detail is a page, not a modal, so VoiceOver focus order stays simple.

## Recent view for the jour fix

Status: decided 2026-12-14, implementation open (ticket kronach-iyw).

A further list view shows what was finished recently, for the daily jour fix.
It has two groups, in this order:

1. Waiting for sign-off: tasks in state fertig (at least one assignee
   approved, not all), all of them, newest approval first. These are the ones
   someone still has to confirm.
2. Closed: tasks in state abgenommen or verworfen whose closing lies within
   the last seven days, newest first.

Closing time needs no new column: for abgenommen it is the newest approval's
created_at, for verworfen it is discarded_at. Content changes that withdraw
approvals remove the task from the accepted group by themselves.

- API: `GET /api/tasks?view=recent`, combinable with the project filter.
- Each row names the state word, the title, who is missing for an approval
  and the date; one element per row, same rules as the dashboard.
- An empty view says plainly that nothing was finished recently.
- Reopen and other actions stay in the detail view, as everywhere.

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
endpoint works on the shared workspace. There is no separate superuser role:
`is_admin` is the only role, every admin may manage users, and the last admin
cannot be demoted.

    POST   /api/setup                 first admin only, works while no users exist
    POST   /api/login                 {email,password} -> cookie or token
    POST   /api/logout
    POST   /api/token                 long-lived token for CLI and MCP, shown once
    POST   /api/password              change own password
    GET    /api/me
    GET    /api/users
    POST   /api/users                 admin only {name,email,password,is_admin}
    PATCH  /api/users/{id}            admin only {name?,email?,is_admin?}; last admin cannot be demoted
    POST   /api/users/{id}/password   self or admin
    GET    /api/export                admin only, complete JSON dump
    POST   /api/import                admin only, replaces all data atomically
    GET    /api/projects
    POST   /api/projects              {title,description}
    PATCH  /api/projects/{id}
    GET    /api/tasks?view=mine|today|open|all&project=&parent=
    POST   /api/tasks                 {project_id,title,description,priority,due,remind,owner_id,assignee_ids,parent_id,notify_email}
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
          owner_id, due_date, remind_at, notify_email default 0,
          started_at, discarded_at, created_at, updated_at)
    task_assignees(task_id, user_id, primary key(task_id,user_id))
    approvals(task_id, user_id, created_at, primary key(task_id,user_id))
    events(id, task_id, actor_id, kind, reason, created_at)
    task_notifications(task_id, trigger, notified_at, primary key(task_id,trigger))
    sessions(token_hash primary key, user_id, created_at, expires_at)

Dates are TEXT in ISO form (2026-12-14), timestamps RFC3339.

There is no per-project approval count. The approver set is exactly the
assignee list; a configurable number would contradict that rule.

## Export and import

`GET /api/export` (admin only) returns a portable JSON dump with
`format_version: 1`, `exported_at` and one array per table: users (including
password_hash and token_hash), sessions, projects, tasks, task_assignees,
approvals, events and task_notifications. All IDs and timestamps are kept, so
a target instance behaves like the source after import. The file is secret:
it contains credential hashes and active sessions. CLI `kh export FILE`
writes it with mode 0600.

`POST /api/import` (admin only) validates the entire dump before touching the
database: format version, unique IDs, non-empty titles, dates and timestamps,
every foreign key, parent project match, acyclic parent chains, allowed
priorities/triggers, and that every task state equals `DeriveState` (accepted
parents may not have open children). It then replaces all tables in one
transaction, inserting tasks before linking parents. Any error leaves the
existing database untouched. CLI `kh import FILE --replace` requires the
explicit flag. Because sessions and users are replaced too, the importing
admin's session and token disappear; sign in with credentials from the dump
afterwards. On a fresh instance, create a temporary admin with `/api/setup`
first, import, then sign in as a restored user.

JSON is used instead of an SQL dump: it is versioned by `format_version`,
independent of SQLite quirks, validated as data before the transaction, and
still readable with a text editor. WAL/SQLite file copies stay a server-side
backup concern, not a client feature.

## Base path

One `khd` process serves exactly one configured `base_path` (for example
`/tasks/gc_und_bird`), so several independent instances can sit behind one
reverse proxy without any tenancy columns or membership rules in the data
model. Empty or `/` keeps the root. `--base-path` overrides `base_path` from
YAML; invalid values make the server exit at startup.

- The router is mounted below the prefix. A request for the prefix without a
  trailing slash redirects to `<base>/`; anything outside the prefix is 404,
  including `/healthz`, `/api/*` and static assets.
- Every server-generated link, form action, redirect, `Next` target, cookie
  `Path`, manifest `id`/`start_url`/`scope`, icon URL, service worker
  `Service-Worker-Allowed` header and cached asset path carries the prefix.
- Existing instance data is unchanged; the base path is only a URL concern, not
  an export/import or storage field.

## Calendar

Status: decided 2026-12-14, implemented (ticket kronach-3q6).

The CalDAV access from lait (`internal/caldav`) moves into kronach as a full
calendar client: viewing, creating, editing and deleting events, so a
screenreader user can manage the calendar in kronach itself. It also serves
planning and scheduling next to the tasks.

- Server-side configuration: `khd` holds the CalDAV credentials either in
  the server config file (`caldav.base_url`, `caldav.username`,
  `caldav.password`) or as fallback via `CALDAV_BASE_URL`, `CALDAV_USERNAME`,
  `CALDAV_PASSWORD` from the environment. Clients never see them.
- New package `internal/caldav`, taken over from lait (same author, BSD-3
  on both sides), including the mutation paths (create, update, delete).
- API behind the normal auth (session cookie or bearer token):
  `GET /api/calendar/calendars`,
  `GET /api/calendar/events?from=YYYY-MM-DD&to=YYYY-MM-DD&calendar=<name>` (dates
  as `YYYY-MM-DD` or local `YYYY-MM-DD HH:MM`; default today to seven days
  ahead; local times),
  `POST /api/calendar/events`, `PATCH /api/calendar/events/{uid}`,
  `DELETE /api/calendar/events/{uid}`.
- Without configuration the endpoints answer with an explicit "calendar is
  not configured" state, not a server error.
- Web UI: accessible calendar view (day/week list, one event per row as one
  element, native forms with explicit Save and Cancel, same rules as the task
  dashboard), plus events on the task dashboard next to tasks with dates.
  The default view "Alle geteilten" merges events from calendars visible to at
  least two users (a foreign calendar, or an owned calendar with an accepted
  share) and labels each event with its calendar. Below the calendar tabs,
  calendars with events in the chosen period come first; calendars without
  events in the period are in the collapsed "Weitere" disclosure. The
  "Neuer Termin" form stays below the event list and has a labelled calendar
  select. Single calendars keep the `?calendar=<name>` view. After saving a
  new event, the shared view returns to "Alle geteilten" when the chosen
  calendar is visible there; if it is not shared, it opens that calendar so
  the new event is visible. The shown week is preserved through a hidden
  `from` field. Creating from a single-calendar view keeps redirecting to the
  chosen calendar.
  Calendar links and form options show only the owner and the share count:
  the owner is matched to a tracker user name by the first word of the
  principal display name (longest matching user-name prefix wins; unknown
  owners fall back to the display name, empty own owners to the current user
  name), and shares appear as "geteilt (n)" only when n > 0. A foreign
  calendar counts as shared with the current user (so it shows at least 1).
  Emails, full names, access levels and pending notes stay out of the web
  labels. Duplicate display names get a short URL ID in the link label and a
  stable reference (short ID, URL fallback) in `?calendar=` and form values so
  selecting a duplicate reaches the correct calendar; unique names keep the
  plain name. The calendar list API keeps the detailed sharing metadata
  (`owner`, `shares`). For all-day events `end` is the exclusive iCal DTEND;
  `caldav.AllDayLastDay` converts it to the inclusive last day for web labels
  (`ganztägig bis 2026-12-27`) and `kh calendar events` (`all day, until
  2026-12-27`), while the raw API value stays exclusive for round-tripping.
- Web UI, CLI and MCP consume the API like every other endpoint; no client
  talks CalDAV directly. MCP exposes the calendar tools for agents.
- Later: matching due dates with existing events.

## Later

- optional labels
