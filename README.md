# Rate your Mate

Eine Webanwendung für LAN-Partys, bei der sich Spieler gegenseitig mit Achievements bewerten können.

## ✨ Features

- 🎮 **Steam Login** - Authentifizierung über Steam OpenID
- 💰 **Credit System** - Spieler erhalten automatisch Credits über Zeit
- 🏆 **Achievement Voting** - Spieler bewerten sich gegenseitig mit vordefinierten Achievements
- 📺 **Live Timeline** - Alle Votes in Echtzeit via WebSocket
- 🥇 **Leaderboard** - Top 3 pro Achievement
- 💬 **Chat** - Integrierter Chat für die Community
- 🎲 **Games** - Übersicht der aktuellen Spiele
- ✨ **Spiele hervorheben** - Admins geben Spielen einen funkensprühenden Rahmen, live bei allen Spielern
- 👥 **Passend zur Gruppengröße** - Spiele, die alle zusammen spielen können, tragen ein Band; die Schwellen kommen aus den Helm-Werten

## 📸 Screenshots

### Games
Übersicht der aktuellen Spiele auf der LAN-Party.

![Games](docs/screenshots/games.png)

Die gepinnten Spiele stehen oben. „Alle Multiplayer Spiele“ darunter ist beim Öffnen der Seite zugeklappt und lässt sich per Klick auf die Überschrift auf- und zuklappen.

Admins sehen auf jeder Spielkarte einen ✨-Knopf. Er schaltet einen funkensprühenden Rahmen ein und aus, für beliebig viele Spiele gleichzeitig. Die Änderung erscheint per WebSocket sofort bei allen verbundenen Spielern. Die Hervorhebung bleibt bis zum Ausschalten bestehen, auch über einen Neustart des Backends. Dafür genügen Admin-Rechte; das Admin-Passwort (`secrets.adminPassword`) wird hier nicht abgefragt.

Ein Band unter dem Bild zeigt, ob ein Spiel zur Gruppengröße passt. Ab `PLAYER_HIGHLIGHT_PRIMARY` Spielern ist es leuchtend limettengrün („Platz für alle 8“), darunter ab `PLAYER_HIGHLIGHT_SECONDARY` Spielern gedämpft („Platz für 6“). Grundlage ist die maximale Spielerzahl aus den Spiel-Metadaten ([game_metadata.json](backend/defaults/game_metadata.json), überschreibbar mit `gameMetadata`). Spiele ohne Eintrag bekommen kein Band.

```yaml
backend:
  env:
    PLAYER_HIGHLIGHT_PRIMARY: "8"    # example
    PLAYER_HIGHLIGHT_SECONDARY: "4"  # example
```

### Rate Player
Bewerte deine Mitspieler mit positiven oder negativen Achievements.

![Rate Player](docs/screenshots/rate-player.png)

### Leaderboard
Sieh dir die Top 3 Spieler pro Achievement an.

![Leaderboard](docs/screenshots/leaderboard.png)

### Timeline
Verfolge alle Votes in Echtzeit – wer hat wen mit welchem Achievement bewertet?

![Timeline](docs/screenshots/timeline.png)

### Chat
Kommuniziere mit anderen Spielern während der LAN-Party.

![Chat](docs/screenshots/chat.png)


## 🚀 Installation

### Voraussetzungen

- Kubernetes Cluster
- Helm 3.x
- Steam Web API Key ([hier beantragen](https://steamcommunity.com/dev/apikey))

### Helm Repository hinzufügen

```bash
helm repo add rate-your-mate https://guided-traffic.github.io/rate-your-mate
helm repo update
```

### Installation

```bash
helm install rate-your-mate rate-your-mate/rate-your-mate -f values.yaml
```

## ⚙️ Konfiguration

| Parameter | Beschreibung | Default |
|-----------|--------------|---------|
| `secrets.steamApiKey` | Steam Web API Key (erforderlich) | `""` |
| `secrets.jwtSecret` | JWT Secret für Token-Signierung (erforderlich) | `""` |
| `secrets.adminPassword` | Optionales Admin-Passwort: wenn gesetzt, prüft das Backend es bei jedem Admin-Request außer dem Hervorheben von Spielen (Header `X-Admin-Password`, das Admin-Panel fragt es einmal pro Sitzung ab) | `""` |
| `backend.env.BACKEND_URL` | Öffentliche URL des Backends; daraus entstehen Steam-Login-`return_to` und die Prüfung des Callbacks (bei aktivem Ingress mit `ingress.host` automatisch gesetzt) | `"http://localhost:8080"` |
| `backend.env.CREDIT_INTERVAL_MINUTES` | Minuten zwischen Credit-Vergabe (Minimum 1, kleinere Werte werden auf 1 gesetzt; im Admin-Panel änderbar, dort gesetzte Werte haben Vorrang) | `"10"` |
| `backend.env.CREDIT_MAX` | Maximale Credits, die ein Spieler aufsparen kann (im Admin-Panel änderbar, dort gesetzte Werte haben Vorrang) | `"5"` |
| `backend.env.NEGATIVE_VOTE_MAX_POINTS` | Maximale Punkte pro negativer Bewertung (1 bis 3; positive Bewertungen gehen immer bis 3) | `"1"` |
| `backend.env.NEGATIVE_VOTE_COST` | Credits pro Punkt einer negativen Bewertung (Minimum 1; ein positiver Punkt kostet 1). Über `CREDIT_MAX` kann sich niemand eine negative Bewertung leisten | `"3"` |
| `backend.env.JWT_EXPIRATION_DAYS` | JWT Gültigkeit in Tagen | `7` |
| `backend.env.ADMIN_STEAM_IDS` | Steam IDs mit Admin-Rechten: komma-separierter String oder YAML-Liste (IDs als String quoten) | `""` |
| `backend.env.BANNED_STEAM_IDS` | Steam IDs, die sich nie anmelden dürfen: komma-separierter String oder YAML-Liste (IDs als String quoten) | `""` |
| `backend.env.PINNED_GAME_IDS` | Steam App IDs, die oben in der Spieleliste stehen, in dieser Reihenfolge: komma-separierter String oder YAML-Liste | `""` |
| `backend.env.PLAYER_HIGHLIGHT_PRIMARY` | Spiele für mindestens so viele Spieler bekommen ein leuchtendes Band, gedacht für die Größe der LAN-Party (`"0"` = aus) | `"0"` |
| `backend.env.PLAYER_HIGHLIGHT_SECONDARY` | Spiele unterhalb des ersten Werts, aber für mindestens so viele Spieler, bekommen ein gedämpftes Band (`"0"` = aus) | `"0"` |
| `ingress.enabled` | Ingress aktivieren | `false` |
| `ingress.hosts` | Ingress Hosts Konfiguration | `[]` |

Alle verfügbaren Optionen findest du in der [values.yaml](helm/rate-your-mate/values.yaml).

### 🗳️ Votingzeit der LAN-Party

Im Admin-Panel lässt sich unter „Votingzeit der LAN-Party“ ein Zeitraum mit Beginn und Ende eintragen. Nur in diesem Zeitraum nimmt das Backend Bewertungen an, und nur in ihm entstehen neue Credits. Ohne Votingzeit ist das Voting jederzeit offen.

### 💾 Einstellungen im Admin-Panel

Alle Einstellungen des Admin-Panels liegen in der Datenbank und gelten auch nach einem Neustart oder Update: Credit-Intervall, maximale Credits, Mindest-Votes, Voting-Pause, negative Bewertungen an/aus, Abstimmungs-Sichtbarkeit, Votingzeit und Countdown.

Für `CREDIT_INTERVAL_MINUTES`, `CREDIT_MAX` und `COUNTDOWN_TARGET` gilt: Ein abweichender Wert aus dem Admin-Panel hat Vorrang vor den Helm Values, auch wenn diese sich später ändern. Wer im Admin-Panel wieder den Wert aus den Helm Values einträgt, gibt ihnen die Kontrolle zurück. Welche Werte aus der Datenbank kommen, steht beim Start im Log des Backends.

### 🚫 Spieler per Deployment sperren

Steam IDs in `backend.env.BANNED_STEAM_IDS` können sich nicht anmelden – auch bei einer frischen Installation mit leerer Datenbank. Der Bann wird beim Login und bei jedem API-/WebSocket-Request geprüft; Tokens, die vor dem Bann ausgestellt wurden, werden nach dem Rollout abgelehnt. Er hat Vorrang vor `ADMIN_STEAM_IDS` und lässt sich nicht über das Admin-Panel aufheben (Admin-Bans aus dem Panel liegen weiterhin in der Datenbank und gelten ebenfalls sofort für bereits ausgestellte Tokens).

```yaml
backend:
  env:
    BANNED_STEAM_IDS: "76561198000000000,76561198000000001"  # example
    # or as a list, one ID per line with room for a comment:
    # BANNED_STEAM_IDS:
    #   - "76561198000000000"  # example
    PINNED_GAME_IDS:
      - 730     # CS2, example
      - 945360  # Among Us, example
```

```bash
helm upgrade --install rate-your-mate rate-your-mate/rate-your-mate -f values.yaml \
  --set-string backend.env.BANNED_STEAM_IDS=76561198000000000  # example
```

Steam IDs immer als String übergeben: Unquotiert in YAML wird die 17-stellige ID als Float gelesen und verliert Stellen – das Chart bricht das Rendern in dem Fall mit einer Fehlermeldung ab.

## 🗄️ Datenbank-Konfiguration

Rate your Mate unterstützt drei Datenbank-Backends: SQLite, MySQL/MariaDB und PostgreSQL. Für Produktion ist PostgreSQL der empfohlene Weg.

### SQLite (Standard)

SQLite ist der Standard und ideal für kleine Events. Die Daten werden in einer lokalen Datei gespeichert.

```yaml
database:
  type: sqlite
  sqlite:
    path: /app/data/rate-your-mate.db

backend:
  persistence:
    enabled: true
    size: 1Gi
```

### MySQL

Für größere Events oder produktive Umgebungen kann MySQL verwendet werden.

```yaml
database:
  type: mysql
  mysql:
    host: mysql.example.com
    port: 3306
    user: rate_your_mate
    password: secret
    database: rate_your_mate
```

#### MySQL mit externem Secret (empfohlen für Produktion)

```yaml
database:
  type: mysql
  mysql:
    existingSecret:
      name: mysql-credentials
      keys:
        host: mysql-host
        port: mysql-port
        user: mysql-user
        password: mysql-password
        database: mysql-database
```

#### MySQL TLS-Konfiguration

```yaml
database:
  type: mysql
  mysql:
    # ... andere Optionen
    tls:
      enabled: true
      skipVerify: false  # Auf true setzen um Hostname-Verifikation zu überspringen
      caSecret:
        name: mysql-ca-cert
        key: ca.crt
```

#### MySQL Connection Pool

```yaml
database:
  type: mysql
  mysql:
    pool:
      maxOpenConns: 25      # Maximale offene Verbindungen
      maxIdleConns: 5       # Maximale idle Verbindungen
      connMaxLifetime: 5m   # Maximale Lebensdauer einer Verbindung
      connMaxIdleTime: 1m   # Maximale Idle-Zeit einer Verbindung
```

### PostgreSQL

```yaml
database:
  type: postgres
  postgres:
    host: postgres.example.com   # example
    port: 5432
    user: rate_your_mate         # example
    password: secret             # example – landet in einem vom Chart erzeugten Secret, nicht im Pod-Spec
    database: rate_your_mate
    sslMode: prefer
```

Die Datenbank wird beim ersten Start angelegt, falls sie fehlt (dafür braucht der User das Recht `CREATEDB`). Das Schema legt die Anwendung selbst per Migration an.

#### PostgreSQL mit CloudNativePG (empfohlen für Produktion)

Das `<cluster>-app`-Secret eines CloudNativePG-Clusters lässt sich direkt verwenden; Datenbank und Owner legt der Operator an. Der Host im Secret ist der kurze Service-Name `<cluster>-rw` – Rate your Mate muss dann im selben Namespace laufen.

```yaml
database:
  type: postgres
  postgres:
    existingSecret:
      name: rym-db-app            # example: <cluster>-app
      keys:
        host: host
        port: port
        user: username
        password: password
        database: dbname
    sslMode: verify-full
    caSecret:
      name: rym-db-ca             # example: <cluster>-ca
      key: ca.crt
```

#### PostgreSQL TLS

`sslMode` entspricht libpq `sslmode`. `prefer` (Default) fällt ohne Warnung auf Klartext zurück, `require` verschlüsselt ohne den Server zu prüfen; nur `verify-full` mit `caSecret` authentifiziert den Server (CA und Hostname).

#### PostgreSQL Connection Pool

```yaml
database:
  type: postgres
  postgres:
    pool:
      maxOpenConns: 25
      maxIdleConns: 5
      connMaxLifetime: 5m
      connMaxIdleTime: 1m
```

### Umgebungsvariablen (für lokale Entwicklung)

```bash
# Datenbank-Auswahl
DB_TYPE=postgres                 # "sqlite", "mysql" oder "postgres" (Default: sqlite)
DB_PATH=data/rate-your-mate.db   # SQLite Datenbankpfad

# MySQL-Konfiguration
MYSQL_HOST=localhost
MYSQL_PORT=3306
MYSQL_USER=rate_your_mate
MYSQL_PASSWORD=secret
MYSQL_DATABASE=rate_your_mate

# MySQL TLS
MYSQL_TLS_ENABLED=false
MYSQL_TLS_SKIP_VERIFY=false
MYSQL_TLS_CA_CERT=/path/to/ca.pem

# MySQL Connection Pool
MYSQL_MAX_OPEN_CONNS=25
MYSQL_MAX_IDLE_CONNS=5
MYSQL_CONN_MAX_LIFETIME=5m
MYSQL_CONN_MAX_IDLE_TIME=1m

# PostgreSQL-Konfiguration
POSTGRES_HOST=localhost
POSTGRES_PORT=5432
POSTGRES_USER=rate_your_mate
POSTGRES_PASSWORD=secret
POSTGRES_DATABASE=rate_your_mate
POSTGRES_SSLMODE=prefer          # disable, allow, prefer, require, verify-ca, verify-full
POSTGRES_SSLROOTCERT=/path/to/ca.crt

# PostgreSQL Connection Pool
POSTGRES_MAX_OPEN_CONNS=25
POSTGRES_MAX_IDLE_CONNS=5
POSTGRES_CONN_MAX_LIFETIME=5m
POSTGRES_CONN_MAX_IDLE_TIME=1m
```

### Tests gegen echte Datenbanken

Die Repository-Tests laufen immer gegen SQLite und zusätzlich gegen PostgreSQL bzw. MySQL, wenn die Verbindung per Umgebungsvariable gesetzt ist. Jeder Test bekommt eine eigene, zufällig benannte Datenbank.

```bash
docker run -d --name rym-pg -p 5432:5432 -e POSTGRES_PASSWORD=test postgres:18.7-alpine        # example
docker run -d --name rym-maria -p 3306:3306 -e MARIADB_ROOT_PASSWORD=test mariadb:11.8.10     # example

cd backend
RYM_TEST_POSTGRES_HOST=127.0.0.1 RYM_TEST_POSTGRES_USER=postgres RYM_TEST_POSTGRES_PASSWORD=test \
RYM_TEST_MYSQL_HOST=127.0.0.1 RYM_TEST_MYSQL_USER=root RYM_TEST_MYSQL_PASSWORD=test \
  go test ./...
```

## 🎨 Credits

Achievement-Icons von [Game-icons.net](https://game-icons.net) unter [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/) Lizenz.

## 📄 Lizenz

Apache 2.0
