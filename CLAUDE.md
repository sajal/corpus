# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Corpus is a self-hosted MCP (Model Context Protocol) server acting as a central repository of personal fitness/health data. Written in Go; module path is `github.com/sajal/corpus`.

Read [ARCHITECTURE.md](ARCHITECTURE.md) before making design decisions — it defines the storage layout (append-only dated NDJSON flat files), the Source/Pipeline plugin interfaces, and the MCP tool surface. The project is in the design phase; keep ARCHITECTURE.md in sync with any implementation choices.

## Commands

- Build: `go build -o build/ ./...`
- Run: `go run ./cmd/corpus`
- Test: `go test ./...` (single test: `go test ./path/to/pkg -run TestName`)
- Vet: `go vet ./...`

## Rules

- Never write compiled artifacts into the working tree — no binaries in the repo root or package directories. All build/test binaries go to `build/` (gitignored): `go build -o build/ ./...`, and for compiled test binaries `go test -c -o build/ ./path/to/pkg`.
- Keep README.md current: after any change that affects goals, features, status, or usage, update README.md in the same change.
- Data files on disk outlive releases. Corpus must always be able to read data written by every past release: any change to the on-disk format (record fields, file naming, partitioning, directory layout) must ship with a migration path for existing data — either transparent read-compatibility or an explicit `corpus migrate` step. Never make a format change that strands old files.
- Keep `corpus.example.toml` (repo root) in sync with the config the code actually reads: every option present, each with a comment explaining what it does, and its default value or a realistic example (placeholder credentials only, never real secrets). Any change that adds, removes, or alters a config option updates the example file in the same change.

## Structure

- `cmd/corpus/` — CLI (`corpus serve -config corpus.toml`).
- `internal/core/` — `Record` (the storage unit: `ts`/`id`/`data`) and config loading.
- `internal/store/` — flat-file engine: append-only NDJSON, one file per stream per UTC day, last-wins dedup by record ID on read.
- `internal/timeline/` — the `corpus/timezone` timeline stream; resolves which local timezone is in effect at any instant.
- `internal/mcp/` — MCP server (official `modelcontextprotocol/go-sdk`, streamable HTTP, bearer auth; no unauthenticated mode).
- `internal/web/` — owner-facing web UI + JSON API (`/api/localtime`).
- `deploy/` — reference deployment: systemd unit, nginx vhosts (internal web / public MCP), deploy notes. Keep generic — no operator-specific details (cert management stays the user's concern).

To run locally: `cp corpus.example.toml corpus.toml`, set `bearer_token`, then `go run ./cmd/corpus serve`. `corpus.toml` and `data/` are gitignored.
