# kronach

Kronach ist ein kleiner Aufgaben-Tracker für wenige Nutzer: Go, SQLite, eine
HTTP-API, ein Server-Binary und ein CLI-Binary.

Der frühere Vikunja-Client liegt nur noch als Referenz unter `api/`,
`adapter/`, `internal/core`, `internal/service` und `pkg/`. Die neue Linie ist
der Tracker unter `internal/tracker` und `internal/httpapi`, die CLI unter
`cmd/`; Design und Regeln stehen in `docs/design/tracker-server.md`.

## Bauen

    export GOTOOLCHAIN=auto
    scripts/build.sh

Das legt `kronach` (CLI) und `kronachd` (Server) im Wurzelverzeichnis ab. Beide
sind in `.gitignore` verankert und gehören nicht ins Repository.

## Server

    ./kronachd --addr :8080 --db kronach.db

Beim ersten Start ist die Datenbank leer. Der Server druckt den Aufruf für
den ersten Admin (POST /api/setup). Danach:

- Browser: Login über POST /api/login, Session-Cookie.
- CLI und MCP: POST /api/token liefert ein langlebiges Bearer-Token.

Optionale E-Mail-Erinnerungen (nur für Aufgaben mit `notify_email`) aktiviert
man mit `--smtp-host` und `--smtp-from` oder den Umgebungsvariablen
`SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD` und `SMTP_FROM`.
Ohne diese Angaben geht keine Mail hinaus.

Der Kalender ist optional und wird über die Umgebungsvariablen
`CALDAV_BASE_URL`, `CALDAV_USERNAME` und `CALDAV_PASSWORD` am Server aktiviert;
ohne sie melden die Kalender-Endpunkte ausdrücklich „not configured". Die
Zugangsdaten bleiben auf dem Server, Clients sprechen nur die HTTP-API
(`/api/calendar/...`).

## Als App auf iPhone und iPad

Der Server liefert ein Web-App-Manifest, ein Apple-Touch-Icon und die
Standalone-Meta-Tags mit. In Safari die Oberfläche öffnen und anmelden, dann
Teilen -> Zum Home-Bildschirm -> Hinzufügen wählen. Das Icon heißt "Aufgaben"
und startet die Oberfläche ohne Safari-Adressleiste; die Sitzung bleibt wie im
Browser erhalten. Nach einem Update des Icons oder Manifests das Icon einmal
neu anlegen, falls iOS noch die alte Version zeigt.

## CLI

    ./kronach login mspernau@gmail.com <passwort> --baseurl http://127.0.0.1:8080
    ./kronach --script list --all
    ./kronach --script show 12
    ./kronach --script new "Milch kaufen" --project 1 --due 2026-12-20 --assignee Pe
    ./kronach --script edit 12 --title "Neuer Titel"
    ./kronach --script start 12
    ./kronach --script finish 12
    ./kronach --script reject 12 --reason "nicht fertig"
    ./kronach --script reopen 12
    ./kronach --script discard 12 --reason "erledigt sich anders"
    ./kronach --script comment 12 "Notiz"
    ./kronach --script events 12

`start`, `finish`, `reject`, `reopen` und `discard` bewegen die Aufgabe durch
den Lebenszyklus; `edit` ändert nur Inhalte. `projects`, `project-new`,
`project-archive`, `project-unarchive`, `users` und `me` runden den Ablauf ab.
Ohne `--script` startet nach dem Befehl die interaktive Eingabe.

Der Kalender nutzt dieselbe API:

    ./kronach --script calendar calendars
    ./kronach --script calendar events --from 2026-12-15 --to 2026-12-22
    ./kronach --script calendar new --summary "Zahnarzt" --start "2026-12-16 10:00" --end "2026-12-16 11:00" --calendar Privat --alarm-minutes 30
    ./kronach --script calendar update <uid-prefix> --location "Praxis"
    ./kronach --script calendar delete <uid-prefix> --calendar Privat

Zeiten sind lokale Zeiten (`YYYY-MM-DD HH:MM`); ein bloßes Datum ist ein
ganztägiger Termin. Kurze UID-Präfixe werden aufgelöst; Löschen verweigert
fremde Kalender.

## Prüfen

    scripts/check-all.sh

Das Skript fährt gofmt, `go fix -diff`, Build, vet, Tests, Race-Tests,
staticcheck, govulncheck, die Lizenzprüfung und eine Live-Probe gegen das
gebaute `kronachd`.

## Aufbau

- `internal/tracker`: Regeln und Speicher. Der Zustand einer Aufgabe wird
  immer abgeleitet (`DeriveState`), nie vom Client gesetzt.
- `internal/httpapi`: HTTP-Schicht, Auth per Session-Cookie oder Bearer-Token.
- `cmd/kronachd`: Server-Binary (Flags, Signal-Handling, Exit-Codes).
- `cmd/`: neue CLI und MCP-Tools auf der HTTP-API.
- `api/`, `adapter/`, `internal/core`, `internal/service`, `pkg/`:
  alter Vikunja-Client, nur noch Referenz.
- `docs/design/`: Design-Dokumente.

## Sprache

Code, Bezeichner, Kommentare und Fehlermeldungen sind englisch. Inhalte
(README, Design-Dokumente, Commit-Nachrichten) dürfen deutsch sein, mit echten
Umlauten.
