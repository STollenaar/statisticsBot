# statisticsBot

A Discord bot that records every message in a guild into a local DuckDB database
and answers questions about it: word counts, who said something most, charts,
LLM summaries, semantic search and mood analysis.

Everything runs locally against the DuckDB file. The only external services are
Discord itself, an Ollama endpoint for the LLM commands, AWS Parameter Store for
secrets, and Backblaze B2 for backups.

## How it works

The bot joins a guild and listens on the gateway. Every created or edited
message is written to `messages` (append-only — an edit inserts a new `version`
rather than updating in place), and in the background it is also embedded for
semantic search and classified for mood.

History is handled separately. On startup the bot walks each channel back to the
newest message it already has, and three long-running jobs fill the gaps:
missing messages, missing embeddings, missing moods. Those jobs take hours to
days, so they run detached, record progress in the database, and resume if the
process restarts.

| Package | Responsibility |
|---|---|
| `cmd/statisticsbot` | startup, gateway, command registration, signal handling |
| `internal/commands` | one package per slash command |
| `internal/database` | DuckDB access, schema migrations, ingestion |
| `internal/embeddings` | local ONNX inference — embeddings and mood, one hugot session |
| `internal/jobs` | the three background jobs and their shared state machine |
| `internal/routes` | internal HTTP API on `:8080` |
| `internal/backup` | DuckDB export, tar.zst, upload to B2 |
| `internal/restore` | the other direction: decrypt an archive back into a database file |

## Commands

| Command | What it does |
|---|---|
| `/count <word> [user] [channel]` | how many times a word was used |
| `/max [user] [word] [channel]` | who used a word the most. `user` and `word` are mutually exclusive |
| `/last <user> [word] [channel]` | when someone last said something |
| `/semantic <query> [limit]` | semantic search over message embeddings, paginated |
| `/summarize <unit>` | LLM summary of the last *unit* of messages in the channel |
| `/mood <unit>` | LLM mood analysis, grouped by topic |
| `/plot` | interactive chart builder (select menus plus a date-range modal), see below |
| `/help` | lists the commands |
| `/admin …` | operator-only, see below |

`unit` is a duration like `2h` or `3d`, parsed by `util.ParseTimeArg`.

### `/plot`

Pick a chart type, a metric, a grouping and a date range; the bot renders the
chart with go-echarts, screenshots it in the bundled headless Chrome and posts
the PNG.

| Metric | Source | Groupings |
|---|---|---|
| message count / avg. length / frequency | `messages` | user, date, channel |
| reaction count | `reactions` | user, date, channel, **emoji** |
| bot interaction count | `bot_messages` | user, bot |
| **mood count / intensity** | `message_moods` | emotion, and emotion against user, channel, hour or date |
| **semantic similarity** | `message_embeddings` | between users, between channels |
| **topic clusters** | `message_embeddings` | messages (projected), topics against date |
| **semantic novelty** | `message_embeddings` | date |

Chart types: pie, graph (line), histogram (bar), sunburst, heatmap, river
(ThemeRiver), radar, scatter and network (force-directed). The grouping menu
only offers combinations the chosen chart can actually draw, so a river always
has time on its axis and a scatter is always of individual messages.

The embedding metrics are computed in Go rather than by DuckDB, because they
need pairwise comparisons between aggregates or a projection of individual
vectors. Guard rails worth knowing:

- Similarity compares **mean** embeddings per user or channel, capped at the 12
  most talkative subjects so the matrix stays readable.
- The projection and clustering charts work from a reservoir sample of 1,500
  messages, reduced to two dimensions by PCA and split into six clusters by
  k-means. Both are seeded fixedly, so the same question twice draws the same
  picture, but the sample itself is redrawn each render.
- Clusters are named after the sampled message closest to each centre.
- No query reads more than `database.maxAnalyticsRows` (200,000) vectors.

Custom guild emoji render as **images** on the axes rather than as `:name:`
text: the base64 bytes already cached in the `emojis` table are inlined as data
URIs into an ECharts rich-text label. Unicode emoji need
`fonts-noto-color-emoji`, which the Dockerfile installs — without it the base
image has only DejaVu and they render as blank boxes.

### `/admin`

Gated on `ADMIN_USER_ID` matching the invoking user — one global operator, not a
per-guild role. (A role mask via `default_member_permissions` cannot express
that; see TODO.md for why.)

| Subcommand | What it does |
|---|---|
| `summary list` | page through recorded `/summarize` invocations, retry or re-post one |
| `semantic status` | embedding coverage and backfill progress |
| `semantic backfill` | start the embedding backfill |
| `semantic list` | page through recorded `/semantic` searches |
| `mood status` | mood classification coverage and backfill progress |
| `mood backfill` | start the mood backfill |
| `messages status` | message sync progress |
| `messages sync` | scan every channel for messages the database is missing |

## Background jobs

Three jobs, all driven by the same state machine in `internal/jobs`:

| Job | Work | Bound by |
|---|---|---|
| embedding backfill | embed messages with no vector | CPU |
| mood backfill | classify messages with no mood | CPU |
| message sync | walk every channel's history for missing messages | Discord REST rate limits |

Properties worth knowing:

- **Only one run of each job at a time.** A second start returns HTTP 409, or
  says so in Discord.
- **Progress is persisted** to `job_runs`, so a restart knows how far a job got.
- **A job interrupted by a restart is resumed automatically** at startup. This
  is safe because nothing is checkpointed: each job re-derives its remaining
  work from the database, so a resumed run simply processes what is still
  missing.
- **Throughput depends on the host.** Inference runs on hugot's pure-Go
  backend, so both backfills are CPU-bound and sequential behind a single
  pipeline lock. The mood classifier is a much larger model than the embedding
  one and is correspondingly slower per message. Over a large history these are
  long jobs — check `/admin … status` for the rate and ETA this deployment is
  actually achieving rather than assuming a figure.

## Internal HTTP API

Listens on `:8080`. Intended to stay inside the cluster; the CronJobs in
`terraform/kubernetes/cronjobs.tf` are its only callers.

| Route | Purpose |
|---|---|
| `GET /ping` | reachability check. The only route exempt from auth |
| `PUT /fixMessages` | start the message sync (202, returns immediately) |
| `GET /fixMessages` | message sync progress |
| `DELETE /fixMessages` | delete rows with a null date, empty content or empty guild |
| `PUT /fixEmbeddings` | start the embedding backfill (202) |
| `GET /fixEmbeddings` | embedding backfill progress |
| `PUT /fixMoods` | start the mood backfill (202) |
| `GET /fixMoods` | mood backfill progress |
| `PUT /fixEmojis` | fetch and store guild emoji images |
| `POST /backup` | export the database and upload it to B2 |
| `POST /userMessages` | look up a user or message; body is `{"type": "user"\|"message", …}` |
| `GET /debug` | runtime, container, DuckDB and job diagnostics. **Only registered when `DEBUG` is set**; 404 otherwise |
| `GET /debug/pprof/…` | Go pprof profiles (`heap`, `goroutine`, `allocs`, `profile`, `trace`). Same `DEBUG` gate |

Liveness and readiness are on a **separate** port (`HEALTH_PORT`), serving
`/health` and `/ready`. `/ready` only reports OK once the gateway is connected.

### Authentication

Every route except `GET /ping` requires the shared token, as either header:

```
Authorization: Bearer <token>
X-Auth-Token: <token>
```

Three states, and the third is the important one:

| Config | Behaviour |
|---|---|
| no token set | serves unauthenticated, with a startup `WARN` |
| token resolved | 401 without a valid token |
| token configured but unreadable | **503 on everything** — fails closed rather than silently serving open |
| **`DEBUG` set** | **auth is bypassed on every route**, whatever the token says |

`DEBUG` disabling auth is deliberate — it lets `go tool pprof` fetch profiles
directly, which it cannot do otherwise — but it opens `DELETE /fixMessages`,
`POST /backup` and `POST /userMessages` along with them. Do not set `DEBUG` on a
deployment reachable from outside the cluster. The bot logs a `WARN` naming this
on every start.

## Configuration

All configuration is environment variables. Secrets follow a pair convention:
`X` holds a literal value, `AWS_X` holds an AWS Parameter Store path read at
runtime. Set one or the other.

### Required

| Variable | Notes |
|---|---|
| `DISCORD_TOKEN` or `AWS_PARAMETER_NAME` | bot token, or the SSM path holding it. Startup fails without one |
| `DUCKDB_PATH` | directory holding `statsbot.db` |

### General

| Variable | Default | Notes |
|---|---|---|
| `ADMIN_USER_ID` | — | the single user allowed to run `/admin` |
| `HEALTH_PORT` | — | port for `/health` and `/ready` |
| `AWS_REGION` | — | used by the SSM and B2 clients |
| `TERMINAL_REGEX` | `(\.\|,\|:\|;\|\?\|!)$` | trailing punctuation stripped during word counting |
| `DEBUG` | `false` | enables `GET /debug`; also settable with the `-debug` flag |

### Internal API

| Variable | Notes |
|---|---|
| `HTTP_AUTH_TOKEN` / `AWS_HTTP_AUTH_TOKEN` | shared token for every route but `GET /ping` |

### Ollama

| Variable | Default | Notes |
|---|---|---|
| `OLLAMA_URL` | — | **include the path**, e.g. `host:11434/v1/chat/completions`. The client does not append one |
| `OLLAMA_MODEL` | `llama3.2:3b` | |
| `OLLAMA_AUTH_TYPE` | — | `basic` or `api_key`; unset means no auth |
| `OLLAMA_AUTH_USERNAME` / `AWS_OLLAMA_AUTH_USERNAME` | — | for `basic` |
| `OLLAMA_AUTH_PASSWORD` / `AWS_OLLAMA_AUTH_PASSWORD` | — | for `basic` |
| `OLLAMA_API_KEY` / `AWS_OLLAMA_API_KEY` | — | for `api_key` |

The request and response shapes are OpenAI-style (`max_tokens`,
`choices[].message.content`), which is why the URL must point at
`/v1/chat/completions` and not Ollama's native `/api/chat`.

### Backups

| Variable | Default | Notes |
|---|---|---|
| `B2_BUCKET` | — | destination bucket |
| `B2_PREFIX` | `statisticsbot` | key prefix |
| `B2_REGION` | — | |
| `B2_ENDPOINT` | derived from `B2_REGION` | `https://s3.<region>.backblazeb2.com` |
| `B2_KEY_ID` / `AWS_B2_KEY_ID` | — | |
| `B2_APPLICATION_KEY` / `AWS_B2_APPLICATION_KEY` | — | |
| `BACKUP_RECIPIENTS` / `AWS_BACKUP_RECIPIENTS` | — | age **public** key(s) backups are encrypted to, comma separated |
| `BACKUP_ENCRYPTION` | — | `off` uploads plaintext; anything else leaves encryption on |

### Querying the live database

| Variable | Default | Notes |
|---|---|---|
| `QUACK_LISTEN` | — | quack URI to serve on, e.g. `quack:0.0.0.0:9494`. Unset leaves the server off |
| `QUACK_TOKEN` / `AWS_QUACK_TOKEN` | — | shared secret clients attach with; **at least 16 characters** |
| `QUACK_DISABLE_SSL` | — | `true` serves plain HTTP; only behind a TLS proxy or a port-forward |
| `QUACK_ALLOW_WRITES` | — | `true` drops the read-only filter for a one-off import |
| `DUCKDB_EXTENSION_DIRECTORY` | — | where `quack` and `httpfs` live; the image sets it to the copies it ships |

Credentials are read per run, so rotating them in SSM takes effect without a
restart.

The recipient follows the same `X` / `AWS_X` pair convention as the secrets
above, even though a public key is not a secret: the deployment sets
`AWS_BACKUP_RECIPIENTS=/statisticsbot/encryption_public` and the value is
resolved per backup, so rotating the key needs neither an apply nor a restart.
**With neither variable set, backups fail rather than uploading plaintext**, and
a parameter that is configured but cannot be read is an error rather than being
mistaken for no recipient at all.

## Flags

| Flag | Default | Notes |
|---|---|---|
| `-guild <id>` | — | register commands to one guild instead of globally |
| `-debug` | `false` | debug logging |
| `-rmcmd` | `true` | deregister commands on shutdown |
| `-purgecmd` | `false` | delete all registered commands and exit |

## Running locally

```sh
export DISCORD_TOKEN=...          # or AWS_PARAMETER_NAME
export DUCKDB_PATH=./             # statsbot.db is created here
export ADMIN_USER_ID=...
go run ./cmd/statisticsbot -guild <test-guild-id>
```

Schema migrations in `internal/database/changelog/*.sql` are applied in
filename order on startup and recorded in `database_changelog` with a checksum —
editing an applied migration is refused rather than silently diverging. Add a
new numbered file instead.

The embedding and mood models are downloaded from HuggingFace into `./models/`
relative to the working directory on first use (~90MB and ~500MB).

Running with `-guild` is strongly preferred while developing: global command
registration propagates slowly and is shared with the real bot.

## Deployment

GitHub Actions builds a static binary, packages it with `Dockerfile`, pushes to
ECR and applies the terraform. Two terraform states:

- `terraform/kubernetes` — service, PVC and the CronJobs that call the HTTP API
- `terraform/kubernetes_statisticsbot` — the deployment itself

Apply `terraform/kubernetes` first: the deployment reads values from that
state's outputs.

Secrets reach the bot through Vault. The pod is annotated for the Vault agent,
which injects AWS credentials at `/vault/secrets/aws/credentials`; the bot then
reads each `AWS_*` path from Parameter Store itself.

The CronJobs are mostly `suspend = true` — they exist to be triggered manually
or enabled temporarily. Only the backup runs on a schedule, daily at 03:00.

## Querying the live database

DuckDB allows one writer, and that writer is the bot: a second process cannot
open `statsbot.db` even read-only while it runs. That is why the backup exports
through the bot's own connection, and it used to mean ad-hoc queries required
stopping it. Instead the bot serves the database over DuckDB's `quack`
protocol ([internal/database/quack.go](internal/database/quack.go)), so clients
attach over the network and see live data, backfills included.

Terraform sets `QUACK_LISTEN=quack:0.0.0.0:9494` and points
`AWS_QUACK_TOKEN` at `/statisticsbot/quack_token`; the service exposes 9494 on
ClusterIP only. Connect with a DuckDB 2.0 client:

```sh
kubectl port-forward svc/statisticsbot 9494:9494
```

```sql
ATTACH 'quack:localhost:9494' AS sb (
    TOKEN '<the parameter value>',
    SSL_FINGERPRINT '<from the startup log>');
SELECT count(*) FROM sb.latest_messages;
```

The fingerprint is logged at start (`quack server … ssl_fingerprint: …`) and is
stable across restarts, because the certificate is kept in `quack/` beside the
database on the volume.

Quack has no read-only mode of its own — a client could otherwise `DELETE` a
million messages — so three things narrow it, all in place before the listener
accepts anything:

- an authorization hook that admits only `SELECT` (as DuckDB parses it) plus
  bare `BEGIN`/`COMMIT`/`ROLLBACK`, rejecting writes, DDL, `COPY`, `SET`,
  `ATTACH`, `INSTALL`/`LOAD`, `PRAGMA`, `CALL`, the sequence functions, the
  file readers and the server's own functions;
- DuckDB's external file access, switched off once the server is up, leaving
  only the spill directory and `DUCKDB_PATH` writable — the latter because the
  backup runs `EXPORT DATABASE` into a staging directory there, and locking it
  out would leave the bot running while quietly breaking every backup;
- the token, which the server refuses to start without at 16 characters.

Two things worth knowing. A client's own session still runs its own SQL locally,
so `COPY … TO`, `read_csv` and `INSTALL` work on the *client's* machine against
rows it may already read; that is how `ATTACH` works and is not the server's to
refuse. And client queries execute inside the bot's process, sharing its CPU and
its 12 GiB limit, so a heavy analytical query competes with the backfills, and a
client that leaves a transaction open delays checkpoints until it ends.

`QUACK_ALLOW_WRITES=true` drops the read-only filter for a one-off import. File
access stays off, and the filter is reinstalled on the next start, so it cannot
persist by accident.

## Backup and restore

`POST /backup` runs `EXPORT DATABASE` to Parquet, tars it with zstd compression,
encrypts it, and uploads it to B2 under
`<B2_PREFIX>/statsbot-<timestamp>.tar.zst.age`. Nothing is ever overwritten;
pruning old backups is not automated.

Parquet rather than a copy of `statsbot.db`, because DuckDB's storage format is
not guaranteed readable across versions while the exported `schema.sql` and
`load.sql` pair is.

### Encryption

A backup is every message the bot has ever seen, so it is encrypted in-process
before it reaches the network — the layers run `tar` -> `zstd` -> `age` ->
upload, in that order, because ciphertext does not compress.

Encryption is **asymmetric**, which is the part worth understanding: the
deployment holds only the age *public* key, so the bot can write backups it
cannot itself read. Someone who takes the pod, or the B2 credentials, or the
bucket, gets ciphertext. The private key is generated once and kept off the
cluster:

```sh
go run ./tools/backupkey > backup-identity.key   # private key to the file,
                                                 # public key printed to stderr
```

Store the public key in SSM, where the bot reads it:

```sh
# the public key is the age1... line tools/backupkey printed to stderr
aws ssm put-parameter --name /statisticsbot/encryption_public \
    --type String --value 'age1...' --overwrite
```

Keep `backup-identity.key` somewhere that outlives the machine it was made on.
**It is the only thing that can read those backups and there is no recovery
path** — that is the trade the asymmetry buys.

Several recipients can be listed in the parameter, comma separated, and the
archive is encrypted to all of them. That is how a key gets rotated: add the new
one, wait for the backups you care about to roll over, then drop the old one.
Nothing is re-encrypted and nothing is redeployed — the next backup reads the
parameter again.

Two deliberate behaviours:

- With `BACKUP_RECIPIENTS` unset, a backup **fails**. It does not fall back to
  plaintext. Uploading the whole message history in the clear should not happen
  because a variable went missing, so the plaintext path has to be asked for by
  name with `BACKUP_ENCRYPTION=off`.
- Recipients are resolved before the export runs, so a mistyped key costs
  milliseconds instead of failing after minutes of writing gigabytes of staging
  files.

`age` rather than something assembled from `crypto/cipher`: the archive is
gigabytes and streams straight into the uploader, so it has to be a *streaming*
AEAD — plaintext split into chunks, each numbered so chunks cannot be reordered
or dropped, with the last one marked so a truncated file fails to decrypt
instead of decrypting to a prefix. That is the STREAM construction, and age
implements exactly it over ChaCha20-Poly1305.

A restore replaces the database wholesale; there is no partial or incremental
path. `tools/restore` does the import and checks it:

```sh
# unpack the archive and build a database beside it
go run ./tools/restore -archive statsbot-<timestamp>.tar.zst.age \
    -identity backup-identity.key

TABLE                 ROWS     IN ARCHIVE
bot_messages          67335    67335
database_changelog    9        9
...
message_embeddings    1062057  1062057
messages              1124109  1124109

restored restored/statsbot.db (10 tables, 1.5 GiB extracted, decrypted) in 24s
```

Whether an archive is encrypted is read from its first bytes rather than its
name, so a download that lost the `.age` suffix still works and the plaintext
backups taken before this existed still restore with no extra flags. The private
key comes from `-identity` or `BACKUP_IDENTITY_FILE`; `BACKUP_IDENTITY` takes the
key inline for a one-off, which is the worse option because it leaves a private
key in the process environment.

Every table is counted against the Parquet file it was loaded from, because
`load.sql` is a series of `COPY` statements and a restore that quietly loaded
nine tables out of ten would otherwise look exactly like a successful one. A
mismatch is reported and stops the run.

To put it into service, stop the bot and swap the file in:

```sh
kubectl scale deployment/statisticsbot --replicas=0
go run ./tools/restore -archive statsbot-<timestamp>.tar.zst.age \
    -identity backup-identity.key -replace /duckdb
kubectl scale deployment/statisticsbot --replicas=1
```

`-replace` renames the existing database **and its write-ahead log** aside with
a timestamp rather than deleting them. The WAL has to move with it: DuckDB
replays a stale `.wal` against whatever `.db` sits beside it and fails with an
internal error about replaying a log that does not match. Because it renames
rather than truncates, doing this while the bot is up will not corrupt
anything — the bot keeps serving from the file it already has open and only
picks up the restored data when it restarts.

Budget disk for roughly three times the archive: the extracted export, the
database built from it, and the archive itself. The 1.65 GiB production backup
expands to a 2.6 GiB database.

The equivalent by hand, if you have the `duckdb` CLI but not this repo — note
the import must target a **fresh** file, since importing over an existing
database collides on the tables that are already there:

```sh
aws s3 cp --endpoint-url "$B2_ENDPOINT" \
    "s3://$B2_BUCKET/$B2_PREFIX/statsbot-<timestamp>.tar.zst" .
tar --zstd -xf statsbot-<timestamp>.tar.zst -C export/
duckdb statsbot.db "IMPORT DATABASE 'export'"
```

Views and indexes come back with the data: `schema.sql` carries the
`latest_messages` view and the reactions index, so a restored database needs no
repair. The migration changelog is a table like any other, so it is restored
too and the bot skips every migration on next start rather than re-running them.

Two things the bot repairs by itself afterwards, so a slightly stale backup is
usually fine: the startup sync walks each channel for messages newer than what
was restored, and the embedding and mood backfills refill whatever the restored
snapshot is missing.

## Notes and known gaps

`TODO.md` is the working list, including items deliberately not being done and
why. The ones most likely to surprise:

- Inference is CPU-only, so backfilling a large history is slow. How slow
  depends entirely on the host; the status views report the live rate and ETA.
- CI has no `go vet` gate, by decision rather than oversight — see TODO.md.
  The tests that exist cover the things reading the code will not tell you.
  `internal/util/charts`: that each chart query parses, that the vector maths
  separates data known to be separable, and that every chart type comes out of
  headless Chrome as a picture with data in it. `internal/backup`: that the
  encryption round trip returns the archive byte for byte, that truncation is
  detected, and that the wrong key fails. The screenshot cases skip when no
  browser is present; each test file's header has the one-liner for running
  them in the deployment image. Give each package its own `DUCKDB_PATH` — a
  single shared one fails, because DuckDB allows one writer and the test
  binaries run in parallel.
- `DELETE /fixMessages` deletes rows. Read it before running it.

### Debugging memory

With `DEBUG` set, `GET /debug` reports the container limit and usage, the Go
heap broken down (live, fragmentation, held-but-idle, non-heap), process RSS,
DuckDB's usage per allocation tag, and every job's state. `processRSS` is the
figure the container limit is enforced against; Go's own accounting excludes the
ONNX models.

For *what* is holding memory rather than how much, use pprof. `DEBUG` bypasses
auth (see above), which is what lets pprof fetch the URL itself — it has no flag
for sending an auth header, only TLS client certs:

```sh
kubectl port-forward deploy/statisticsbot 8080:8080

go tool pprof -top http://localhost:8080/debug/pprof/heap   # biggest allocators
go tool pprof -http=:8081 http://localhost:8080/debug/pprof/heap
```

`goroutine`, `allocs`, `profile` and `trace` work the same way. If auth is ever
enforced on these, fetch first and analyse the file instead:

```sh
curl -sS --fail -H "X-Auth-Token: $HTTP_AUTH_TOKEN" \
     -o heap.pprof http://localhost:8080/debug/pprof/heap
go tool pprof -top heap.pprof
```

Inference is the usual answer. hugot's pure-Go backend caches a compiled graph
per distinct input shape and never evicts, so the retained graphs are live Go
heap that no amount of GC pressure will reclaim. The mood pipeline bounds this
with `WithFixedPadding` (one shape, one graph); the embedding pipeline has no
such option and grows with the variety of message lengths it has seen.
