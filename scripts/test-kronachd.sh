#!/bin/sh
# Live battery against the built kronachd binary: setup, login, task lifecycle.
# Usage: ./scripts/test-kronachd.sh ./kronachd
set -eu
cd "$(dirname "$0")/.."
BIN=${1:-./kronachd}
PORT=${KRONACH_TEST_PORT:-18089}
DB=$(mktemp -d)/kronach.db
LOG=$(mktemp)

CALDAV_BASE_URL= CALDAV_USERNAME= CALDAV_PASSWORD= "$BIN" --addr "127.0.0.1:$PORT" --db "$DB" >"$LOG" 2>&1 &
PID=$!
cleanup() {
	kill "$PID" 2>/dev/null || true
	wait "$PID" 2>/dev/null || true
}
trap cleanup EXIT

i=0
until curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; do
	i=$((i + 1))
	if [ "$i" -gt 50 ]; then
		echo "kronachd did not become healthy; log:"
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
curl -fsS "$BASE/manifest.webmanifest" | grep -q '"name":"Aufgaben"' || { echo "manifest name not Aufgaben"; exit 1; }
if curl -fsS "$BASE/manifest.webmanifest" | grep -q "Kronach"; then echo "manifest contains project name"; exit 1; fi
for icon in /apple-touch-icon.png /app-icon-192.png /app-icon-512.png; do
	[ "$(code "$BASE$icon")" = 200 ] || { echo "$icon failed"; exit 1; }
	curl -fsS -D - -o /dev/null "$BASE$icon" | grep -qi '^content-type: image/png' || { echo "$icon content type wrong"; exit 1; }
done
[ "$(code "$BASE/sw.js")" = 200 ] || { echo "service worker failed"; exit 1; }
curl -fsS "$BASE/sw.js" | grep -q 'kronach-static-' || { echo "service worker missing cache name"; exit 1; }
if curl -fsS "$BASE/sw.js" | grep -q '__BUILD_HASH__'; then echo "service worker hash not injected"; exit 1; fi
curl -fsS "$BASE/login" | grep -q 'rel="manifest" href="/manifest.webmanifest"' || { echo "login page missing manifest link"; exit 1; }
curl -fsS "$BASE/login" | grep -q 'name="apple-mobile-web-app-capable" content="yes"' || { echo "login page missing apple standalone meta"; exit 1; }
curl -fsS "$BASE/static/app.js" | grep -q 'navigator.serviceWorker.register("/sw.js"' || { echo "app.js missing service worker registration"; exit 1; }
[ "$(code -b "$JAR" "$BASE/")" = 200 ] || { echo "dashboard failed"; exit 1; }
curl -fsS -b "$JAR" "$BASE/" | grep -q "Haushalt" || { echo "dashboard missing project tab"; exit 1; }
curl -fsSL -b "$JAR" -c "$JAR" "$BASE/tasks" -d "title=Webaufgabe&priority=2&project_id=1" | grep -q "Angelegt: Webaufgabe" || { echo "quick add failed"; exit 1; }
curl -fsS -b "$JAR" "$API/tasks?view=recent" | grep -q "Testaufgabe" || { echo "recent api missing closed task"; exit 1; }
curl -fsS -b "$JAR" "$BASE/recent" | grep -q "Kürzlich" || { echo "recent page failed"; exit 1; }
[ "$(code -X POST "$API/tasks" -b "$JAR" -d '{"project_id":1,"title":"Mit Mail","assignee_ids":[1],"notify_email":true}')" = 201 ] || { echo "notify flag create failed"; exit 1; }
curl -fsS -b "$JAR" "$API/tasks/3" | grep -q '"notify_email":true' || { echo "notify flag not persisted"; exit 1; }

# CLI against the same live server; use a throwaway config directory.
CLI=./kronach
[ -x "$CLI" ] || { echo "kronach CLI binary missing"; exit 1; }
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

echo "kronachd live battery ok"
