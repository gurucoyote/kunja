# kronach

Kronach ist ein kleiner Aufgaben-Tracker für wenige Nutzer: Go, SQLite, eine
HTTP-API, ein Server-Binary (`khd`) und ein CLI-Binary (`kh`).

Die Linie ist der Tracker unter `internal/tracker` und `internal/httpapi`, die
CLI unter `cmd/`; Design und Regeln stehen in `docs/design/tracker-server.md`.

## Bauen

    export GOTOOLCHAIN=auto
    scripts/build.sh

Das legt `kh` (CLI) und `khd` (Server) im Wurzelverzeichnis ab. Beide sind in
`.gitignore` verankert und gehören nicht ins Repository.

## Server

    ./khd --config /root/kronach-local/khd.yaml

Die Konfiguration steht in einer YAML-Datei (Standard:
`~/.config/kronach/config.yaml`, über `--config` auch pro Instanz). Ohne
Datei gelten Defaults. Ein Beispiel:

    listen: "127.0.0.1:8080"
    database: "/root/kronach-local/kronach.db"
    title: "GC & Bird Aufgaben"
    base_path: "/tasks/gc_und_bird"
    secure_cookies: false
    smtp:
      host: smtp.example.org
      port: 587
      username: "..."
      password: "..."
      from: "tasks@example.org"
    caldav:
      base_url: https://caldav.example.org
      username: "..."
      password: "..."

`title` setzt den Instanznamen für Browser-Titel, Homescreen-Icon und Manifest
(Standard "Aufgaben"). `base_path` ist optional: Mit einem Wert wie
`/tasks/gc_und_bird` läuft die ganze Instanz unter diesem Präfix; alle Links,
Formulare, Weiterleitungen, Cookies, Manifest und Service Worker tragen es, und
Anfragen außerhalb des Präfixes beantwortet der Server mit 404. Der Wert muss
mit `/` beginnen, ohne abschließenden Schrägstrich (er wird entfernt), und darf
je Segment nur ASCII-Buchstaben, Ziffern und `- _ . ~` enthalten; ungültige
Werte brechen den Start ab. Für nginx den Pfad unverändert an `khd` weiterreichen
(`location /tasks/gc_und_bird { proxy_pass http://127.0.0.1:8081; ... }`),
siehe `CONFIGURATION.md`. Flags wie `--addr`, `--db`, `--title`, `--base-path`
und `--smtp-*` überschreiben die Datei; die alten Umgebungsvariablen `SMTP_*`
und `CALDAV_*` dienen nur als Fallback, wenn die Datei sie nicht setzt. Ein
explizit angegebenes, fehlendes `--config` bricht den Start ab.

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
Teilen -> Zum Home-Bildschirm -> Hinzufügen wählen. Das Icon trägt den Namen
aus `title` (Standard "Aufgaben") und startet die Oberfläche ohne
Safari-Adressleiste; die Sitzung bleibt wie im Browser erhalten. Nach einem
Update des Icons, Manifests oder Titels das Icon einmal neu anlegen, falls iOS
noch die alte Version zeigt.

## CLI

    ./kh login mspernau@gmail.com <passwort> --baseurl http://127.0.0.1:8080
    ./kh --script list --all
    ./kh --script show 12
    ./kh --script new "Milch kaufen" --project 1 --due 2026-12-20 --assignee Pe
    ./kh --script edit 12 --title "Neuer Titel"
    ./kh --script start 12
    ./kh --script finish 12
    ./kh --script reject 12 --reason "nicht fertig"
    ./kh --script reopen 12
    ./kh --script discard 12 --reason "erledigt sich anders"
    ./kh --script comment 12 "Notiz"
    ./kh --script events 12

`start`, `finish`, `reject`, `reopen` und `discard` bewegen die Aufgabe durch
den Lebenszyklus; `edit` ändert nur Inhalte. `projects`, `project-new`,
`project-archive`, `project-unarchive`, `users` und `me` runden den Ablauf ab.

Benutzerverwaltung (Admin):

    ./kh --script user-new "Pe" pe@example.org --admin
    ./kh --script user-edit pe@example.org --name "Pe" --email pe@example.org
    ./kh --script user-edit 2 --admin=false
    ./kh --script user-password pe@example.org
    ./kh --script user-password 2

`user-new NAME EMAIL [PASSWORD]` legt einen Nutzer an (`--admin` macht ihn zum
Admin), `user-edit USER` ändert Name, E-Mail oder Admin-Flag (`--name`,
`--email`, `--admin`; `--admin=false` entfernt das Admin-Recht) und
`user-password USER [PASSWORD]` setzt das Passwort eines Nutzers (ID, E-Mail
oder Name). Benutzerverwaltung ist Admins vorbehalten; der letzte Admin kann
nicht herabgestuft werden. Ohne Passwortangabe kommt eine verdeckte
Terminalabfrage; als Argument eignen sich die Befehle für Skripte. Ein Admin
kann jedes Passwort zurücksetzen, andere Nutzer nur ihr eigenes. Ohne
`--script` startet nach dem Befehl die interaktive Eingabe.

Der Kalender nutzt dieselbe API:

    ./kh --script calendar calendars
    ./kh --script calendar events --from 2026-12-15 --to 2026-12-22
    ./kh --script calendar new --summary "Zahnarzt" --start "2026-12-16 10:00" --end "2026-12-16 11:00" --calendar Privat --alarm-minutes 30
    ./kh --script calendar update <uid-prefix> --location "Praxis"
    ./kh --script calendar delete <uid-prefix> --calendar Privat

Zeiten sind lokale Zeiten (`YYYY-MM-DD HH:MM`); ein bloßes Datum ist ein
ganztägiger Termin. Kurze UID-Präfixe werden aufgelöst; Löschen verweigert
fremde Kalender.

In der Weboberfläche ist `Kalender` standardmäßig die Ansicht „Alle
geteilten“: Sie zeigt die Termine aller Kalender, die mindestens zwei Nutzer
sehen (fremde/geteilte Kalender oder eigene Kalender mit mindestens einer
angenommenen Freigabe), und nennt bei jedem Termin den Kalender. Kalender mit
Terminen im gewählten Zeitraum stehen als Reiter vorn, Kalender ohne Termine
darin unter „Weitere“. Das Formular „Neuer Termin“ steht unter der
Terminliste und hat eine sichtbare Kalenderauswahl. Kalenderlinks und
Auswahlfelder nennen nur den Besitzer (Kurzname, z. B. `Martin` oder `Pe`) und
bei Freigaben `geteilt (Anzahl)`; bei gleichen Namen wird eine kurze Kennung
aus der Kalender-URL angehängt (z. B. `Privat [17DC73C8]`), und die Kennung
sorgt auch dafür, dass der richtige Kalender geöffnet wird. Nach dem Speichern
eines neuen Termins bleibt man in „Alle geteilten“ und in der angezeigten
Woche, wenn der gewählte Kalender dort sichtbar ist; sonst öffnet sich dieser
Kalender. Bei mehrtägigen Ganztagsterminen liefert die API `end` als exklusives
iCal-Ende; die Webansicht und `kh calendar events` zeigen den letzten Tag
einschließlich (z. B. `ganztägig bis 2026-12-27` bzw. `until 2026-12-27`).

## Export und Import

    ./kh export /root/kronach-backup.json
    ./kh import /root/kronach-backup.json --replace

`export` lädt einen vollständigen JSON-Dump der Datenbank herunter (nur als
Admin): Benutzer samt Passwort- und Token-Hashes, Sitzungen, Projekte,
Aufgaben, Zuweisungen, Genehmigungen, Verlauf und E-Mail-Benachrichtigungen.
IDs und Zeitstempel bleiben erhalten, damit alle Verweise den Transfer
überstehen. Die Datei wird mit Modus 0600 geschrieben und enthält Geheimnisse;
sie gehört nicht ins Repository und nicht in einen öffentlichen Ordner.

`import` ersetzt alle Daten auf der Zielinstanz atomar. Die Datei wird vorher
vollständig geprüft (Formatversion, Fremdschlüssel, Datumswerte, abgeleitete
Aufgabenzustände, Elternketten, Zyklen); bei einem Fehler bleibt die
bestehende Datenbank unverändert. `--replace` ist Pflicht, weil der Import
alle vorhandenen Benutzer und Sitzungen überschreibt. Auf einer frischen
Instanz legt man zuerst einen Admin per `/api/setup` an, importiert dann und
meldet sich danach mit den Zugangsdaten aus dem Dump neu an (der Token des
temporären Admins verschwindet mit der alten Datenbank). `-` als Dateiname
liest beziehungsweise schreibt die JSON-Daten auf stdin/stdout.

JSON statt SQL-Dump: eine Zeile pro Tabelle, versioniert und unabhängig von
SQLite-Dialekten; der Import läuft in einer Transaktion und ist damit
einfacher abzusichern als ausgeführtes SQL.

## Projektstandards und CI

- `.github/workflows/ci.yml` prüft Build, Vet und Tests auf Linux und Windows,
  den Lint-Job (gofmt, go fix, tidy, staticcheck, govulncheck) und die
  Live-Battery.
- `scripts/check-all.sh` ist das lokale Gate: gofmt, go fix, tidy, Build,
  Windows-Build, Vet, Tests, Race, staticcheck, govulncheck, Lizenzprüfung,
  Binaries und Live-Battery.
- Code, Bezeichner, Flags, Fehlertexte und Commits sind englisch; deutsch sind
  die UI-Beschriftungen, E-Mail-Texte und die Dokumentation für Martin.
- Der Go-Modulpfad ist `github.com/gurucoyote/kronach`; die Veröffentlichung
  auf GitHub steht noch aus.
- AGENTS.md beschreibt Arbeitsweise, Tests, Tickets, Git und Session-Abschluss.

## Prüfen

    scripts/check-all.sh

Das Skript fährt gofmt, `go fix -diff`, Build, vet, Tests, Race-Tests,
staticcheck, govulncheck, die Lizenzprüfung und eine Live-Probe gegen das
gebaute `khd`.

## Aufbau

- `internal/tracker`: Regeln und Speicher. Der Zustand einer Aufgabe wird
  immer abgeleitet (`DeriveState`), nie vom Client gesetzt.
- `internal/httpapi`: HTTP-Schicht, Auth per Session-Cookie oder Bearer-Token.
- `cmd/kronachd`: Server-Binary `khd` (Konfigurationsdatei, Signal-Handling,
  Exit-Codes).
- `cmd/`: neue CLI und MCP-Tools auf der HTTP-API.
- `docs/design/`: Design-Dokumente.
- `.github/workflows/ci.yml`: Linux-/Windows-Tests, Lint und Live-Battery.

## Sprache

Code, Bezeichner, Flags, Kommentare, Fehlermeldungen und Commit-Nachrichten
sind englisch. Deutsch sind die UI-Beschriftungen, E-Mail-Texte und die
Dokumentation für Martin, mit echten Umlauten.
