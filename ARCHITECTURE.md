# Architecture

Corpus is a single Go binary (`corpus serve`) hosting three interfaces over a shared core:

```
                    ┌─────────────────────────────────────────────┐
                    │                 corpus daemon               │
                    │                                             │
  AI agents ──MCP──▶│  MCP server ─┐                              │
                    │              ├─▶ pipeline engine ─▶ store   │
  Browser ──HTTP───▶│  web UI    ──┘         ▲                    │
                    │                        │                    │
  Devices ──HTTP───▶│  ingest API ─▶ source plugins               │
                    │                        │                    │
                    │  scheduler ────────────┘  (periodic pulls)  │
                    └─────────────────────────────────────────────┘
                                             │
                                             ▼
                              flat files: data/<source>/<stream>/YYYY/YYYY-MM-DD.ndjson
```

## Design principles

1. **Flat files are the database.** Everything of record is a plain file on disk. The daemon can be killed, the data dir copied, restic-backed-up, or grepped at any time.
2. **Append-only, eventually quiescent.** Data is partitioned into one file per stream per day of *event time*, and records are appended to the file for the day they occurred. Backfill is a first-class case — unofficial upstream APIs break, and data arrives in batches after gaps — so appending to an old day's file is normal, not an anomaly. Files are never rewritten in place; most days go quiet once their data has landed, which keeps restic dedup cheap.
3. **Registries, not frameworks.** Sources and pipelines are Go packages that register themselves. The core knows only the interfaces.
4. **Agents ask for what they need.** The MCP surface is discovery-oriented: agents list what exists, then request raw streams or parameterized derived features. Corpus does the processing so agents don't ingest megabytes of raw samples.
5. **Old files never strand.** Data on disk outlives releases: every version of corpus can read data written by every past version. On-disk format changes (record fields, file naming, partitioning, layout) ship with either transparent read-compatibility or an explicit `corpus migrate` step.

## Storage layout

```
data/
  garmin/                        # source
    heart_rate/                  # stream
      2026/
        2026-07-05.ndjson
    sleep/
      2026/...
  xdrip/
    glucose/
      2026/...
  manual/
    nutrition/
      2026/...
  corpus/
    timezone/                    # built-in: the timezone timeline (see below)
      2026/...
  _state/                        # source sync cursors, tokens (excluded from queries)
    garmin.json
```

- **Format: NDJSON** (one JSON object per line). Chosen over CSV because streams have heterogeneous, evolving payloads (a sleep record ≠ a heart-rate sample); CSV export is a pipeline, not a storage concern.
- **Partitioning: per stream, per UTC day.** Storage is deliberately timezone-free; "local day" is a query-time concept resolved via the timezone timeline (see [Time and timezones](#time-and-timezones)), and a local-day query opens at most the two UTC-day files overlapping it. Dated files bound file size, make time-range scans cheap (open only the files overlapping the range), and are restic-friendly.
- **Writes are append-only** through a single writer goroutine per stream (serialized, `O_APPEND`, fsync on interval). A record is appended to the file for its *event date*, whenever it arrives — backfilled records land in the correct old files. Re-ingesting the same range is handled by record IDs + dedup on read, or a compaction pass — never by rewriting history in place.

### Record model

Every line is a `Record`:

```json
{
  "ts": "2026-07-05T04:12:00Z",       // event time, RFC 3339 UTC
  "id": "xdrip:glucose:1751688720",   // stable ID for dedup/idempotent re-ingest
  "data": { "mgdl": 104, "trend": "flat" }
}
```

`ts`, `id`, and `data` are the only fields the core understands. The shape of `data` is owned by the source and described by the stream's schema (see below). Pipelines that need a numeric series declare which field they read (e.g. `data.mgdl`).

## Time and timezones

Daily questions ("how many steps on July 5th?") only make sense in the owner's local time — and the owner travels. Breakfast in Berlin should land on a Berlin morning even if home is Bangkok. So the local timezone is **data, not a setting**:

- **Storage is UTC.** Every `ts` is an absolute instant, stored as RFC 3339 UTC. Sources are responsible for converting whatever their upstream produces (local wall-clock times, epoch millis, other zones) into UTC at ingest. Files are partitioned by UTC day. The storage layer knows nothing about timezones.
- **The timezone timeline is a stream.** A built-in writable stream, `corpus/timezone`, records zone changes as ordinary records: `{"ts": "2026-07-03T20:15:00Z", "data": {"tz": "Europe/Berlin"}}` means "from this instant, local time is Berlin". Being a normal stream, it is appendable via MCP (`append_records` — "I've just landed in Berlin" told to any agent works), backfillable when a change was logged late or wrong, and backed up with everything else. Later, sources that know the device zone (e.g. Garmin) may write to it automatically, with manual entries taking precedence. The config `timezone` value is only the fallback for instants before the first timeline record.
- **"Local" is resolved at query time.** Each instant is projected through the zone in effect *at that instant*. Civil day *D* spans from the first instant whose local date is *D* to the first instant whose local date is *D+1* — so a fly-west travel day is genuinely ~27 hours and a fly-east day is short. `daily_aggregate`/`time_in_range` buckets and default ranges like "yesterday" use these boundaries, and every bucket in a response carries `{date, tz, start_utc, end_utc}` so consumers can see when a day was irregular. Percentages are unaffected by odd-length days; sums (steps, calories) carry a visible asterisk via that metadata.

Because pipelines are pure and nothing local-day-shaped is ever materialized to disk, retroactive edits to the timeline require no migration — corrected bucketing is simply the next query's result. This is also why files are partitioned by UTC day: a local-day partition would be invalidated by timeline edits, forcing repartitioning; UTC partitioning is fixed forever, and a local-day query just reads at most two adjacent UTC-day files.

## Sources (ingestion)

A source is a plugin that gets external data into the store, in one or both modes:

```go
type Source interface {
    Name() string                      // "garmin"
    Streams() []StreamInfo             // streams + JSON-schema-ish field docs
}

// Pull mode: scheduler invokes on an interval; source uses its cursor
// in data/_state/ to fetch only new data.
type Puller interface {
    Pull(ctx context.Context, sink RecordSink) error
}

// Push mode: source registers HTTP handlers on the ingest API
// (e.g. xDrip+ POSTs glucose readings to /ingest/xdrip).
type Pusher interface {
    Routes() []IngestRoute
}
```

Sources are registered in an `init()`-style registry and enabled/configured via the config file. Adding a source = new package under `internal/source/<name>/` + one config stanza. The source owns: authentication with the third party, mapping to `Record`s, and its sync cursor.

There is a third ingestion mode: **agent-written streams**. A source (e.g. `manual`) can declare streams as *writable*, which exposes them to the MCP `append_records` tool — this is how "user tells the nutritionist agent what they ate, agent logs it" works. Writable streams still validate incoming records against the stream's schema; the MCP layer is just another writer, with no special path into the store.

`StreamInfo` carries human/agent-readable metadata: description, units, field names and types, typical sampling frequency. This is what makes MCP discovery useful.

## Pipelines (processing)

A pipeline is a named, parameterized transform from one or more streams to a derived series:

```go
type Pipeline interface {
    Name() string                      // "sliding_window_avg"
    Describe() PipelineInfo            // params schema + docs, for MCP discovery
    Run(ctx context.Context, in StreamReader, params Params) (Series, error)
}
```

Initial built-ins:

| Pipeline             | Example use                                             |
|----------------------|---------------------------------------------------------|
| `sliding_window_avg` | CGM glucose averaged over a 30-minute sliding window    |
| `resample`           | 1 Hz heart rate → 1-minute means                        |
| `daily_aggregate`    | min/max/mean/sum per day (steps, calories)              |
| `time_in_range`      | % of glucose readings within a band, per day            |

Pipelines are pure functions over the store — they never write to `data/`. Results are computed on request (with an optional cache under `cache/`, safe to delete, excluded from backup). This keeps the source-of-truth minimal and lets pipeline logic change without data migrations.

Pipelines compose at the request level: a request names one pipeline over one stream with params. Chaining (resample → window avg) can come later; don't build a DAG engine up front.

## MCP server

The primary consumer interface, built on the official `modelcontextprotocol/go-sdk`. Transport: streamable HTTP (agents are typically remote processes), stdio also supported for local use.

Tools (first iteration):

| Tool             | Purpose                                                            |
|------------------|--------------------------------------------------------------------|
| `list_sources`   | Sources + their streams, with `StreamInfo` metadata (flags writable streams) |
| `list_pipelines` | Available pipelines + parameter schemas                             |
| `query_records`  | Raw records: (source, stream, time range, limit, pagination)        |
| `query_feature`  | Derived data: (pipeline, source, stream, params, time range)        |
| `append_records` | Write records to a *writable* stream (e.g. `manual/nutrition`) — agents as data sources |

Example agent flows:

- *Fitness coach*: `list_sources` → sees `garmin/heart_rate`, `garmin/sleep` → `query_records(garmin, sleep, last 7d)`.
- *Nutritionist*: `list_pipelines` → `query_feature(sliding_window_avg, xdrip, glucose, {window: "30m", field: "data.mgdl"}, last 24h)`; later `append_records(manual, nutrition, [...])` when the user reports a meal.

Responses are JSON with explicit units and timezone info so agents don't guess. Large results are paginated; `query_feature` is the intended way to keep payloads small.

### Authentication

The MCP endpoint is **exposed to the public internet** — that is the point: hosted agents (claude.ai in the browser, Claude mobile) must be able to reach it. So it ships with authentication from day one; there is no unauthenticated mode.

- **OAuth 2.1 per the MCP authorization spec**, because that is what claude.ai custom connectors speak: corpus embeds a minimal single-user authorization server — protected-resource metadata (RFC 9728), dynamic client registration, PKCE, short-lived tokens. The "login" step is the owner approving the connection with the configured credential.
- **Static bearer token** as a second scheme for headless/local clients (scripts, local agents) that can't do an OAuth dance.
- **TLS is required** (claude.ai will only talk to `https://`). Terminate at a reverse proxy, or built-in autocert for the standalone case.

Single-tenant: authentication is all-or-nothing in v1 — any authenticated agent sees all data and all writable streams. A per-agent capability layer (e.g. per-token scopes limiting sources or read/write) can be added later at the MCP boundary without touching the core. The web UI can additionally stay VPN-only since it has no need to be public.

## Web frontend

- Served by the same daemon on the same (or a second) listener: `internal/web`.
- Server-rendered Go templates + a small amount of JS for charts; no SPA build step.
- Read-only over the same store/pipeline APIs the MCP server uses — the web UI is just another consumer, which keeps the core honest.
- Auth: assume a trusted network (VPN) or authenticating reverse proxy in front; additionally support a single static bearer token / basic-auth password in config as a belt-and-braces default.

## Package layout

```
cmd/corpus/          CLI: serve, and later utility subcommands (backfill, compact)
internal/core/       Record, StreamInfo, registries, config
internal/store/      flat-file engine: append, time-range scan, dedup, compaction
internal/pipeline/   engine + built-in pipelines (one file each)
internal/source/     one package per source: garmin/, xdrip/, manual/
internal/mcp/        MCP tools, mapping core types to tool results
internal/web/        HTTP UI + ingest API routes
```

Dependency direction: `mcp`, `web`, `source` → `core`/`store`/`pipeline`. Sources and pipelines never import each other.

## Configuration

Single TOML file (`corpus.toml`): data dir, listen addresses, auth token, then one stanza per enabled source with its credentials/schedule. Secrets stay in the config file or referenced env vars — never in `data/`. A fully commented `corpus.example.toml` at the repo root documents every option with its default or a realistic placeholder, and is kept in sync with the code as part of any config change.

## Deployment

A single static binary (`CGO_ENABLED=0`, tzdata embedded as a fallback — the OS zoneinfo database takes precedence when present). Reference setup in `deploy/`: systemd runs corpus as an unprivileged user with config and data colocated in `/var/lib/corpus`, both listeners bound to localhost, and nginx in front with two vhosts — internal for the web UI, public HTTPS for the MCP endpoint only. TLS terminates at nginx (certificate provisioning is the operator's concern); corpus enforces bearer auth itself, so a misconfigured proxy never exposes an open endpoint.

## Backup story

The backup unit is the `data/` directory. Because past files are immutable and appends are line-oriented, restic snapshots are small and fast. `cache/` and anything reproducible is kept outside `data/`. `data/_state/` (cursors, OAuth tokens) is included so a restore resumes syncing cleanly.

## Open questions (deferred, not blockers)

- Compaction policy for streams with out-of-order or duplicated ingest (currently: dedup on read, compact offline via CLI).
- Whether `query_feature` results should be cacheable to disk keyed by (pipeline, params, day) — decide after measuring real pipeline cost. Backfill complicates invalidation: a cached day must be invalidated when late records land in it.
- Build vs. borrow for the embedded OAuth 2.1 authorization server — survey Go libraries against what claude.ai's connector flow actually requires before writing one.
