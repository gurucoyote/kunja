#!/bin/sh
# Live battery against the built khd binary: setup, login, task lifecycle.
# Usage: ./scripts/test-kronachd.sh ./khd
set -eu
cd "$(dirname "$0")/.."
BIN=${1:-./khd}
PORT=${KRONACH_TEST_PORT:-18089}
PORT2=${KRONACH_TEST_PORT2:-$((PORT + 1))}
PORT3=${KRONACH_TEST_PORT3:-$((PORT + 2))}
DB=$(mktemp -d)/kronach.db
CONF=$(mktemp)
LOG=$(mktemp)
cat >"$CONF" <<EOF
listen: "127.0.0.1:$PORT"
database: "$DB"
title: "GC & Bird Aufgaben"
EOF
DB2=$(mktemp -d)/kronach.db
CONF2=$(mktemp)
LOG2=$(mktemp)
cat >"$CONF2" <<EOF
listen: "127.0.0.1:$PORT2"
database: "$DB2"
title: "Zielinstanz"
EOF
DB3=$(mktemp -d)/kronach.db
CONF3=$(mktemp)
LOG3=$(mktemp)
cat >"$CONF3" <<EOF
listen: "127.0.0.1:$PORT3"
database: "$DB3"
title: "Pfadinstanz"
base_path: "/tasks/gc_und_bird/"
EOF

MISSING_CONF=$(mktemp -d)/missing.yaml
if "$BIN" --config "$MISSING_CONF" >/dev/null 2>&1; then
	echo "explicit missing config should fail"
	exit 1
fi
BAD_CONF=$(mktemp)
cat >"$BAD_CONF" <<EOF
listen: "127.0.0.1:$((PORT + 3))"
database: "$(mktemp -d)/kronach.db"
base_path: "tasks/ohne-slash"
EOF
if "$BIN" --config "$BAD_CONF" >/dev/null 2>&1; then
	echo "invalid base_path should fail"
	exit 1
fi

SMTP_HOST= SMTP_USERNAME= SMTP_PASSWORD= SMTP_FROM= SMTP_PORT= \
	CALDAV_BASE_URL= CALDAV_USERNAME= CALDAV_PASSWORD= \
	"$BIN" --config "$CONF" >"$LOG" 2>&1 &
PID=$!
PID2=
PID3=
cleanup() {
	kill "$PID" 2>/dev/null || true
	if [ -n "$PID2" ]; then
		kill "$PID2" 2>/dev/null || true
		wait "$PID2" 2>/dev/null || true
	fi
	if [ -n "$PID3" ]; then
		kill "$PID3" 2>/dev/null || true
		wait "$PID3" 2>/dev/null || true
	fi
	wait "$PID" 2>/dev/null || true
}
trap cleanup EXIT

i=0
until curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; do
	i=$((i + 1))
	if [ "$i" -gt 50 ]; then
		echo "khd did not become healthy; log:"
		cat "$LOG"
		exit 1
	fi
	sleep 0.1
done

JAR=$(mktemp)
API="http://127.0.0.1:$PORT/api"
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }

[ "$(code -X POST "$API/setup" -d '{"name":"Martin","email":"martin@example.org","password":"start-passwort-1"}')" = 201 ] || { echo "setup failed"; exit 1; }
[ "$(code -X POST "$API/login" -c "$JAR" -d '{"email":"martin@example.org","password":"start-passwort-1"}')" = 200 ] || { echo "login failed"; exit 1; }
[ "$(code -b "$JAR" "$API/me")" = 200 ] || { echo "me failed"; exit 1; }
[ "$(code -X POST "$API/users" -b "$JAR" -d '{"name":"Pe","email":"pe@example.org","password":"pe-passwort-123"}')" = 201 ] || { echo "user failed"; exit 1; }
PEJAR=$(mktemp)
[ "$(code -X POST "$API/login" -c "$PEJAR" -d '{"email":"pe@example.org","password":"pe-passwort-123"}')" = 200 ] || { echo "pe login failed"; exit 1; }
[ "$(code -X POST "$API/projects" -b "$JAR" -d '{"title":"Haushalt"}')" = 201 ] || { echo "project failed"; exit 1; }
[ "$(code -X POST "$API/tasks" -b "$JAR" -d '{"project_id":1,"title":"Testaufgabe","assignee_ids":[1,2]}')" = 201 ] || { echo "task failed"; exit 1; }
[ "$(code -X POST "$API/tasks/1/start" -b "$JAR")" = 200 ] || { echo "start failed"; exit 1; }
[ "$(code -X POST "$API/tasks/1/finish" -b "$JAR")" = 200 ] || { echo "finish failed"; exit 1; }
[ "$(code -X POST "$API/tasks/1/finish" -b "$PEJAR")" = 200 ] || { echo "second finish failed"; exit 1; }
state=$(curl -fsS -b "$JAR" "$API/tasks/1" | sed -n 's/.*"state":"\([^"]*\)".*/\1/p')
[ "$state" = accepted ] || { echo "state=$state, want accepted"; exit 1; }
[ "$(code "$API/tasks/1")" = 401 ] || { echo "unauthenticated request was not 401"; exit 1; }

BASE="http://127.0.0.1:$PORT"
[ "$(code "$BASE/")" = 303 ] || { echo "unauthenticated dashboard was not 303"; exit 1; }
[ "$(code "$BASE/login")" = 200 ] || { echo "login page failed"; exit 1; }
[ "$(code "$BASE/static/app.css")" = 200 ] || { echo "static css failed"; exit 1; }
[ "$(code "$BASE/manifest.webmanifest")" = 200 ] || { echo "manifest failed"; exit 1; }
curl -fsS "$BASE/manifest.webmanifest" | grep -q '"display":"standalone"' || { echo "manifest missing standalone"; exit 1; }
curl -fsS "$BASE/manifest.webmanifest" | grep -q '"start_url":"/"' || { echo "manifest missing start_url"; exit 1; }
curl -fsS "$BASE/manifest.webmanifest" | grep -q '"sizes":"192x192"' || { echo "manifest missing 192 icon"; exit 1; }
curl -fsS "$BASE/manifest.webmanifest" | grep -q '"purpose":"maskable"' || { echo "manifest missing maskable icon"; exit 1; }
curl -fsS "$BASE/manifest.webmanifest" | grep -q '"name":"GC & Bird Aufgaben"' || { echo "manifest name not configured title"; exit 1; }
curl -fsS "$BASE/manifest.webmanifest" | grep -q '"short_name":"GC & Bird Aufgaben"' || { echo "manifest short_name not configured title"; exit 1; }
if curl -fsS "$BASE/manifest.webmanifest" | grep -q "Kronach"; then echo "manifest contains project name"; exit 1; fi
for icon in /apple-touch-icon.png /app-icon-192.png /app-icon-512.png; do
	[ "$(code "$BASE$icon")" = 200 ] || { echo "$icon failed"; exit 1; }
	curl -fsS -D - -o /dev/null "$BASE$icon" | grep -qi '^content-type: image/png' || { echo "$icon content type wrong"; exit 1; }
done
[ "$(code "$BASE/sw.js")" = 200 ] || { echo "service worker failed"; exit 1; }
curl -fsS "$BASE/sw.js" | grep -q 'kronach-static-' || { echo "service worker missing cache name"; exit 1; }
if curl -fsS "$BASE/sw.js" | grep -q '__BUILD_HASH__'; then echo "service worker hash not injected"; exit 1; fi
curl -fsS "$BASE/login" | grep -q 'rel="manifest" href="/manifest.webmanifest"' || { echo "login page missing manifest link"; exit 1; }
curl -fsS "$BASE/login" | grep -q 'name="apple-mobile-web-app-title" content="GC &amp; Bird Aufgaben"' || { echo "login page missing configured apple title"; exit 1; }
curl -fsS "$BASE/login" | grep -q '<title>Anmeldung - GC &amp; Bird Aufgaben</title>' || { echo "login page missing configured title"; exit 1; }
curl -fsS "$BASE/login" | grep -q 'name="apple-mobile-web-app-capable" content="yes"' || { echo "login page missing apple standalone meta"; exit 1; }
curl -fsS "$BASE/static/app.js" | grep -q 'meta\[name="base-path"\]' || { echo "app.js missing base-path meta lookup"; exit 1; }
curl -fsS "$BASE/static/app.js" | grep -q 'navigator.serviceWorker.register(basePath + "sw.js"' || { echo "app.js missing service worker registration"; exit 1; }
[ "$(code -b "$JAR" "$BASE/")" = 200 ] || { echo "dashboard failed"; exit 1; }
DASHBOARD_HTML=$(curl -fsS -b "$JAR" "$BASE/")
echo "$DASHBOARD_HTML" | grep -q "Haushalt" || { echo "dashboard missing project tab"; exit 1; }
echo "$DASHBOARD_HTML" | grep -q '<select id="qproject" name="project_id" required>' || { echo "dashboard missing project select"; exit 1; }
echo "$DASHBOARD_HTML" | grep -q '<option value="1" selected>Haushalt</option>' || { echo "dashboard project select not preselected"; exit 1; }
if echo "$DASHBOARD_HTML" | grep -q 'type="hidden" name="project_id"'; then echo "dashboard still has hidden project_id"; exit 1; fi
curl -fsSL -b "$JAR" -c "$JAR" "$BASE/tasks" -d "title=Webaufgabe&priority=2&project_id=1" | grep -q "Angelegt: Webaufgabe" || { echo "quick add failed"; exit 1; }
curl -fsS -b "$JAR" "$API/tasks?view=recent" | grep -q "Testaufgabe" || { echo "recent api missing closed task"; exit 1; }
curl -fsS -b "$JAR" "$BASE/recent" | grep -q "Kürzlich" || { echo "recent page failed"; exit 1; }
[ "$(code -X POST "$API/tasks" -b "$JAR" -d '{"project_id":1,"title":"Mit Mail","assignee_ids":[1],"notify_email":true}')" = 201 ] || { echo "notify flag create failed"; exit 1; }
curl -fsS -b "$JAR" "$API/tasks/3" | grep -q '"notify_email":true' || { echo "notify flag not persisted"; exit 1; }

# CLI against the same live server; use a throwaway config directory.
CLI=./kh
[ -x "$CLI" ] || { echo "kh CLI binary missing"; exit 1; }
OLD_XDG=${XDG_CONFIG_HOME:-}
XDG_CONFIG_HOME=$(mktemp -d)
export XDG_CONFIG_HOME
"$CLI" --script login martin@example.org start-passwort-1 --baseurl "$BASE" >/dev/null || { echo "cli login failed"; exit 1; }
"$CLI" --script projects | grep -q "Haushalt" || { echo "cli projects failed"; exit 1; }
"$CLI" --script list --all | grep -q "Testaufgabe" || { echo "cli list --all failed"; exit 1; }
cli_out=$("$CLI" --script new "CLI-Aufgabe" --project 1 --due 2026-12-20 --assignee Martin) || { echo "cli new failed"; exit 1; }
echo "$cli_out" | grep -q "Created task" || { echo "cli new output: $cli_out"; exit 1; }
CLI_ID=$(echo "$cli_out" | sed -n 's/.*#\([0-9][0-9]*\).*/\1/p')
[ -n "$CLI_ID" ] || { echo "cli task id missing"; exit 1; }
"$CLI" --script start "$CLI_ID" | grep -q "in_progress" || { echo "cli start failed"; exit 1; }
"$CLI" --script finish "$CLI_ID" | grep -q "accepted" || { echo "cli finish failed"; exit 1; }
"$CLI" --script edit "$CLI_ID" --title "CLI-Aufgabe neu" | grep -q "in_progress" || { echo "cli edit did not withdraw approval"; exit 1; }
"$CLI" --script finish "$CLI_ID" | grep -q "accepted" || { echo "cli second finish failed"; exit 1; }
"$CLI" --script comment "$CLI_ID" "Notiz aus dem CLI-Test" | grep -q "Comment added" || { echo "cli comment failed"; exit 1; }
"$CLI" --script events "$CLI_ID" | grep -q "Notiz aus dem CLI-Test" || { echo "cli events failed"; exit 1; }
"$CLI" --script reject "$CLI_ID" --reason "nicht fertig" | grep -q "in_progress" || { echo "cli reject failed"; exit 1; }
"$CLI" --script discard "$CLI_ID" --reason "Test beendet" | grep -q "discarded" || { echo "cli discard failed"; exit 1; }
"$CLI" --script show "$CLI_ID" --verbose | grep -q '"state": "discarded"' || { echo "cli show failed"; exit 1; }

# CLI user administration through the admin API.
cli_user_out=$("$CLI" --script user-new "CLI Nutzer" cli-nutzer@example.org cli-passwort-1) || { echo "cli user-new failed"; exit 1; }
echo "$cli_user_out" | grep -q "Created user #" || { echo "cli user-new output: $cli_user_out"; exit 1; }
cli_admin_out=$("$CLI" --script user-new "CLI Admin" cli-admin@example.org cli-admin-passwort-1 --admin) || { echo "cli user-new --admin failed"; exit 1; }
echo "$cli_admin_out" | grep -q "Created user #" || { echo "cli user-new admin output: $cli_admin_out"; exit 1; }
cli_users=$("$CLI" --script users) || { echo "cli users failed"; exit 1; }
echo "$cli_users" | grep -q "cli-nutzer@example.org>" || { echo "cli users missing created user"; exit 1; }
if echo "$cli_users" | grep "cli-nutzer@example.org>" | grep -q "(admin)"; then echo "regular user became admin"; exit 1; fi
echo "$cli_users" | grep -q "cli-admin@example.org> (admin)" || { echo "cli users missing admin flag"; exit 1; }
cli_edit_out=$("$CLI" --script user-edit cli-nutzer@example.org --name "CLI Nutzer Neu" --email cli-nutzer-neu@example.org --admin) || { echo "cli user-edit failed"; exit 1; }
echo "$cli_edit_out" | grep -q "Updated user #" || { echo "cli user-edit output: $cli_edit_out"; exit 1; }
cli_users=$("$CLI" --script users) || { echo "cli users after edit failed"; exit 1; }
echo "$cli_users" | grep -q "CLI Nutzer Neu" || { echo "cli user-edit name not listed"; exit 1; }
echo "$cli_users" | grep -q "cli-nutzer-neu@example.org> (admin)" || { echo "cli user-edit email/admin not listed"; exit 1; }
if echo "$cli_users" | grep -q "cli-nutzer@example.org>"; then echo "cli user-edit kept old email"; exit 1; fi
cli_demote_out=$("$CLI" --script user-edit cli-nutzer-neu@example.org --admin=false) || { echo "cli user-edit demote failed"; exit 1; }
echo "$cli_demote_out" | grep -q "Updated user #" || { echo "cli user-edit demote output: $cli_demote_out"; exit 1; }
cli_users=$("$CLI" --script users) || { echo "cli users after demote failed"; exit 1; }
if echo "$cli_users" | grep "cli-nutzer-neu@example.org>" | grep -q "(admin)"; then echo "cli user-edit demote kept admin"; exit 1; fi
cli_password_out=$("$CLI" --script user-password cli-nutzer-neu@example.org cli-passwort-neu-2) || { echo "cli user-password failed"; exit 1; }
echo "$cli_password_out" | grep -q "Password changed" || { echo "cli user-password output: $cli_password_out"; exit 1; }
[ "$(code -X POST "$API/login" -d '{"email":"cli-nutzer-neu@example.org","password":"cli-passwort-neu-2"}')" = 200 ] || { echo "new password login failed"; exit 1; }
[ "$(code -X POST "$API/login" -d '{"email":"cli-nutzer-neu@example.org","password":"cli-passwort-1"}')" = 401 ] || { echo "old password still works"; exit 1; }
[ "$(code -X POST "$API/login" -d '{"email":"cli-nutzer@example.org","password":"cli-passwort-neu-2"}')" = 401 ] || { echo "old email still logs in"; exit 1; }

# Full export/import between two live instances via the CLI and HTTP API.
DUMP_FILE=$(mktemp)
"$CLI" --script export "$DUMP_FILE" | grep -q "Exported" || { echo "cli export failed"; exit 1; }
[ "$(stat -c '%a' "$DUMP_FILE")" = 600 ] || { echo "export file is not private"; exit 1; }
grep -q '"format_version": 1' "$DUMP_FILE" || { echo "export missing format version"; exit 1; }
grep -q '"password_hash"' "$DUMP_FILE" || { echo "export missing password hashes"; exit 1; }
grep -q '"token_hash"' "$DUMP_FILE" || { echo "export missing token hashes"; exit 1; }
grep -q '"title": "Haushalt"' "$DUMP_FILE" || { echo "export missing project"; exit 1; }
grep -q '"title": "Testaufgabe"' "$DUMP_FILE" || { echo "export missing task"; exit 1; }
if "$CLI" --script import "$DUMP_FILE" >/dev/null 2>&1; then
	echo "cli import without --replace should fail"; exit 1
fi
[ "$(code "$API/export")" = 401 ] || { echo "unauthenticated export was not 401"; exit 1; }
[ "$(code -b "$PEJAR" "$API/export")" = 403 ] || { echo "non-admin export was not 403"; exit 1; }
[ "$(code -b "$PEJAR" -X POST "$API/import" --data-binary @"$DUMP_FILE")" = 403 ] || { echo "non-admin import was not 403"; exit 1; }

SMTP_HOST= SMTP_USERNAME= SMTP_PASSWORD= SMTP_FROM= SMTP_PORT= \
	CALDAV_BASE_URL= CALDAV_USERNAME= CALDAV_PASSWORD= \
	"$BIN" --config "$CONF2" >"$LOG2" 2>&1 &
PID2=$!
i=0
until curl -fsS "http://127.0.0.1:$PORT2/healthz" >/dev/null 2>&1; do
	i=$((i + 1))
	if [ "$i" -gt 50 ]; then
		echo "second khd did not become healthy; log:"
		cat "$LOG2"
		exit 1
	fi
	sleep 0.1
done
BASE2="http://127.0.0.1:$PORT2"
API2="$BASE2/api"
[ "$(code -X POST "$API2/setup" -d '{"name":"Ziel","email":"ziel@example.org","password":"ziel-passwort-1"}')" = 201 ] || { echo "target setup failed"; exit 1; }
"$CLI" --script login ziel@example.org ziel-passwort-1 --baseurl "$BASE2" >/dev/null || { echo "target cli login failed"; exit 1; }
"$CLI" --script import "$DUMP_FILE" --replace | grep -q "Imported" || { echo "cli import failed"; exit 1; }
# The importing admin belonged to the replaced database; the restored
# credentials and data must work.
"$CLI" --script login martin@example.org start-passwort-1 --baseurl "$BASE2" >/dev/null || { echo "restored login failed"; exit 1; }
"$CLI" --script projects | grep -q "Haushalt" || { echo "restored project missing"; exit 1; }
"$CLI" --script list --all | grep -q "Testaufgabe" || { echo "restored task missing"; exit 1; }
"$CLI" --script users | grep -q "pe@example.org" || { echo "restored user missing"; exit 1; }
if "$CLI" --script users | grep -q "ziel@example.org"; then echo "target admin survived replace"; exit 1; fi
[ "$(code -X POST "$API2/login" -d '{"email":"ziel@example.org","password":"ziel-passwort-1"}')" = 401 ] || { echo "old target admin can still login"; exit 1; }
# An invalid dump must be rejected without touching the restored data.
BAD_DUMP=$(mktemp)
printf '{"format_version":1}' >"$BAD_DUMP"
if "$CLI" --script import "$BAD_DUMP" --replace >/dev/null 2>&1; then
	echo "invalid import should fail"; exit 1
fi
"$CLI" --script list --all | grep -q "Testaufgabe" || { echo "invalid import damaged restored data"; exit 1; }
[ "$(code "$API2/export")" = 401 ] || { echo "unauthenticated target export was not 401"; exit 1; }
if "$CLI" --script calendar calendars 2>/tmp/kronach-cli-cal.err; then
	echo "cli calendar should fail while unconfigured"; exit 1
fi
grep -q "not configured" /tmp/kronach-cli-cal.err || { echo "cli calendar missing not configured error"; cat /tmp/kronach-cli-cal.err; exit 1; }
if [ -n "$OLD_XDG" ]; then XDG_CONFIG_HOME=$OLD_XDG; else unset XDG_CONFIG_HOME; fi

[ "$(code "$API/calendar/calendars")" = 401 ] || { echo "unauthenticated calendar was not 401"; exit 1; }
[ "$(code -b "$JAR" "$API/calendar/calendars")" = 503 ] || { echo "unconfigured calendar was not 503"; exit 1; }
curl -sS -b "$JAR" "$API/calendar/calendars" | grep -q "not configured" || { echo "missing not configured message"; exit 1; }
[ "$(code -b "$JAR" "$BASE/calendar")" = 200 ] || { echo "calendar page failed"; exit 1; }
curl -fsS -b "$JAR" "$BASE/calendar" | grep -q "nicht konfiguriert" || { echo "calendar page missing unconfigured text"; exit 1; }

# Instance mounted below a URL prefix; it must not expose root paths.
SMTP_HOST= SMTP_USERNAME= SMTP_PASSWORD= SMTP_FROM= SMTP_PORT= \
	CALDAV_BASE_URL= CALDAV_USERNAME= CALDAV_PASSWORD= \
	"$BIN" --config "$CONF3" >"$LOG3" 2>&1 &
PID3=$!
BASE3_ROOT="http://127.0.0.1:$PORT3"
BASE3="$BASE3_ROOT/tasks/gc_und_bird"
i=0
until curl -fsS "$BASE3/healthz" >/dev/null 2>&1; do
	i=$((i + 1))
	if [ "$i" -gt 50 ]; then
		echo "prefixed khd did not become healthy; log:"
		cat "$LOG3"
		exit 1
	fi
	sleep 0.1
done
[ "$(code "$BASE3_ROOT/")" = 404 ] || { echo "prefixed root should be 404"; exit 1; }
[ "$(code "$BASE3_ROOT/healthz")" = 404 ] || { echo "prefixed healthz outside prefix should be 404"; exit 1; }
[ "$(code "$BASE3_ROOT/login")" = 404 ] || { echo "prefixed login outside prefix should be 404"; exit 1; }
[ "$(code "$BASE3/static/app.css")" = 200 ] || { echo "prefixed static css failed"; exit 1; }
LOGIN3=$(curl -fsS "$BASE3/login")
echo "$LOGIN3" | grep -q 'href="/tasks/gc_und_bird/manifest.webmanifest"' || { echo "prefixed login missing manifest link"; exit 1; }
echo "$LOGIN3" | grep -q 'action="/tasks/gc_und_bird/login"' || { echo "prefixed login missing form action"; exit 1; }
echo "$LOGIN3" | grep -q 'name="base-path" content="/tasks/gc_und_bird/"' || { echo "prefixed login missing base-path meta"; exit 1; }
if echo "$LOGIN3" | grep -q 'href="/manifest.webmanifest"'; then echo "prefixed login has unprefixed manifest"; exit 1; fi
MANIFEST3=$(curl -fsS "$BASE3/manifest.webmanifest")
echo "$MANIFEST3" | grep -q '"start_url":"/tasks/gc_und_bird/"' || { echo "prefixed manifest start_url wrong"; exit 1; }
echo "$MANIFEST3" | grep -q '"scope":"/tasks/gc_und_bird/"' || { echo "prefixed manifest scope wrong"; exit 1; }
echo "$MANIFEST3" | grep -q '"src":"/tasks/gc_und_bird/app-icon-192.png"' || { echo "prefixed manifest icon wrong"; exit 1; }
curl -fsS -D - -o /dev/null "$BASE3/sw.js" | grep -qi '^Service-Worker-Allowed: /tasks/gc_und_bird/' || { echo "prefixed service worker allowed header wrong"; exit 1; }
SW3=$(curl -fsS "$BASE3/sw.js")
echo "$SW3" | grep -q 'const BASE_PATH = "/tasks/gc_und_bird/";' || { echo "prefixed service worker base path missing"; exit 1; }
if echo "$SW3" | grep -q '__BASE_PATH__'; then echo "prefixed service worker placeholder not replaced"; exit 1; fi
curl -fsS "$BASE3/static/app.js" | grep -q 'register(basePath + "sw.js"' || { echo "prefixed app.js registration missing"; exit 1; }
SETUP3_HEADERS=$(mktemp)
[ "$(code -D "$SETUP3_HEADERS" -X POST "$BASE3/api/setup" -d '{"name":"Basis","email":"basis@example.org","password":"basis-passwort-1"}')" = 201 ] || { echo "prefixed setup failed"; exit 1; }
grep -qi '^Set-Cookie: kronach_session=.*; Path=/tasks/gc_und_bird' "$SETUP3_HEADERS" || { echo "prefixed session cookie path wrong"; exit 1; }
XDG3=$(mktemp -d)
XDG_CONFIG_HOME="$XDG3" "$CLI" --script login basis@example.org basis-passwort-1 --baseurl "$BASE3" >/dev/null || { echo "prefixed cli login failed"; exit 1; }
XDG_CONFIG_HOME="$XDG3" "$CLI" --script project-new "Basisprojekt" >/dev/null || { echo "prefixed cli project-new failed"; exit 1; }
XDG_CONFIG_HOME="$XDG3" "$CLI" --script projects | grep -q "Basisprojekt" || { echo "prefixed cli projects missing"; exit 1; }
JAR3=$(mktemp)
[ "$(code -X POST "$BASE3/login" -c "$JAR3" -d 'email=basis@example.org&password=basis-passwort-1')" = 303 ] || { echo "prefixed web login failed"; exit 1; }
curl -fsS -b "$JAR3" "$BASE3/" | grep -q "Basisprojekt" || { echo "prefixed dashboard missing project"; exit 1; }

echo "khd live battery ok"
