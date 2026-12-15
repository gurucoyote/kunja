# kronach

Kronach ist ein kleiner Aufgaben-Tracker für wenige Nutzer: Go, SQLite, eine
HTTP-API, ein Server-Binary und ein CLI-Binary.

Die frühere Rolle als Vikunja-CLI-Client steht noch im Baum (`cmd/`, `api/`,
`adapter/`), wird aber nicht mehr weiterentwickelt. Die neue Linie ist der
Tracker unter `internal/tracker` und `internal/httpapi`; Design und Regeln
stehen in `docs/design/tracker-server.md`.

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

Alle Endpunkte stehen in `docs/design/tracker-server.md`.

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
- `cmd/`, `api/`, `adapter/`, `internal/core`, `internal/service`, `pkg/`:
  alter Vikunja-CLI-Client, nur noch Referenz.
- `docs/design/`: Design-Dokumente.

## Sprache

Code, Bezeichner, Kommentare und Fehlermeldungen sind englisch. Inhalte
(README, Design-Dokumente, Commit-Nachrichten) dürfen deutsch sein, mit echten
Umlauten.
