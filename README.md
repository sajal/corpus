# corpus

Corpus is a self-hosted central repository to store and serve personal health/fitness data. Think fitbit, garmin, xdrip+, nutrition, etc. The main motivations are

1. To reclaim ownership of data, and not rely on third parties for its upkeep/availability.
2. To provide AI agents access to the data so they can give me actionable insights.

## Goals

- **Data ownership** — all data lives in plain flat files on local disk. No opaque database; everything is inspectable with standard tools and trivially backed up with restic.
- **Agent-first interface** — an MCP server is the primary API. AI agents (a fitness coach, a nutritionist, ...) discover available data sources and request raw data or derived features (e.g. CGM glucose averaged over a 30-minute sliding window). Agents can also *write* designated streams (e.g. logging a meal the user described). The MCP endpoint is authenticated and safe to expose to the internet, so hosted agents like claude.ai can connect.
- **Modular** — adding a new data source (Garmin, xDrip+, manual nutrition logs) or a new processing pipeline (sliding windows, daily aggregates) means implementing a small Go interface and registering it. No changes to the core.
- **Private by default** — single-tenant, self-hosted. A web frontend lets the owner browse their data, intended to sit behind a VPN or authenticating reverse proxy.

## Non-goals

- Multi-tenancy, user accounts, or sharing.
- Being a general-purpose time-series database. The design favors simplicity and durability over query performance at scale.

See [ARCHITECTURE.md](ARCHITECTURE.md) for the system design.

## Status

Early bootstrap. Working so far:

- Flat-file store engine (append-only NDJSON, partitioned per stream per UTC day).
- The `corpus/timezone` timeline stream, with local time resolved through it.
- MCP endpoint (streamable HTTP, bearer-token auth) with `set_timezone` and `get_local_time` tools.
- Web server with a local-time page (`/`) and `GET /api/localtime`.

Run it: `cp corpus.example.toml corpus.toml`, edit (at minimum set `bearer_token`), then `go run ./cmd/corpus serve`.

## Deployment

Corpus deploys as a single static binary — no containers required. See
[deploy/](deploy/) for the reference setup: a hardened systemd unit,
config and data colocated in `/var/lib/corpus` (one restic snapshot
captures both), and nginx with two vhosts — an internal one for the web
UI and a public HTTPS one exposing only the MCP endpoint. TLS certificate
management is left to the operator.
