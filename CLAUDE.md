# Urbanist Timetable — project conventions

This file is the contract for how code in this repo is written. Read it
before making non-trivial changes. How the code fits together is in
[`docs/ARCHITECTURE.md`](./docs/ARCHITECTURE.md), the TC002 design rules in
[`docs/rendering.md`](./docs/rendering.md), the security model in
[`SECURITY.md`](./SECURITY.md), and the roadmap in
[`docs/PLAN.md`](./docs/PLAN.md).

## What this is

A Go command-line tool and service for public transit departures: it
prints them in a terminal (`departures`), polls them for an AWTRIX NG
clock (Ulanzi TC002, 52 × 16) as one Docker container with a mounted
`config.toml` (`clock run`), and shows them in a browser, with the clock
alongside (`serve`). `host` runs the same pages for several people with accounts.
Only `serve` and `host` listen on a port. What comes next is in
`docs/PLAN.md`, "Direction".

Part of the Urbanist family with *The Urbanist Lexicon* (mjrossi.com) and
*Urbanist Atlas*.

## Architecture rules

- **Agency → system → stop.** An agency publishes the data; a system is
  one schedule with its realtime feeds, one provider; a stop belongs
  to one system. Catalog IDs are `<agency>` or `<agency>-<system>`;
  directory IDs (`mdb-53`, `f-9q9-bart`) work wherever a catalog ID does.
- **Agencies are data, adapters are code.** Most agencies are served by
  the generic GTFS-RT provider through configuration alone. A custom
  provider is only added when that path cannot serve an agency; see
  [`CONTRIBUTING.md`](./CONTRIBUTING.md).
- **Everything past a provider sees only `transit.Departure`.** The
  scheduler, renderer and clock client never import a provider package.
  `internal/layers_test.go` checks this and the other rules on imports.
- **Providers must pass `transittest.Run`** against recorded responses in
  their `testdata/`, or hand-written ones where the source's terms restrict
  redistribution. Tests never call live APIs.
- **Providers are safe for concurrent use.** Boards naming the same
  system share one instance across goroutines.
- **Filtering happens in the core** (`transit.Filter`), not in providers.
- **Providers take `Query.Now`**, never the wall clock, so results are
  reproducible.
- **Every push sets `lifetimeMs`**, so stale data leaves the clock if the
  service stops.
- **Credit every source shown in a browser** (`App.Credits`), and ship no
  agency logo or route symbol. See [`docs/data.md`](./docs/data.md).
- **Saved documents outlive a release.** Renaming or removing a setting that members of
  a hosted site can save, or a catalog ID that accounts use, needs a migration of the
  saved documents in `internal/accounts`. The release before must still be able to read
  the database after any migration, since going back does not undo one.
- **AWTRIX NG rejects unknown keys.** Payload structs in `pkg/awtrix` use
  `omitempty` everywhere and only fields documented in the firmware's
  payload reference.

## Layout

- `cmd/urbanist-timetable/` — thin urfave/cli wrapper: `departures`,
  `stops`, `systems`, `agencies`, `config add|show|edit|remove|tidy|example|validate`, `cache clear`,
  `serve`, `host`, `clock run`, `clock preview`, `completion`. No business logic.
- `pkg/transit/` — the importable core: model, `Provider`, `Filter`,
  `Group`.
- `pkg/transit/registry/` — building providers by name from configuration.
- `pkg/transit/transittest/` — the provider contract suite.
- `pkg/transit/catalog/` — verified systems, one TOML file each in
  `systems/`. `just catalog-check` verifies them live; update `verified`
  when it passes.
- `pkg/transit/providers/<name>/` — one package per provider, registered in
  `pkg/transit/providers/providers.go`.
- `pkg/transit/internal/upstream/` — what providers share for reading
  upstream APIs: a cache for loaded data, URL checks, HTTP redirects.
- `pkg/awtrix/` — typed AWTRIX NG HTTP client.
- `internal/app/` — what the commands do with systems, stops, boards and the
  configuration file, apart from asking and showing. `edit.go` holds changes as
  data, for the web app.
- `internal/accounts/` — accounts, links, sessions and each account's boards in
  SQLite, for `host`. All SQL is here.
- `internal/hosting/` — the hosted site: signing in with a link, and passing a
  request on to the API of its account. Its log must not name stops or boards
  (`PrivateLog`).
- `internal/service/` — running a configuration's boards on the clock, and
  switching to a changed one.
- `internal/reload/` — noticing that the configuration file changed.
- `internal/httpapi/` — the API of `serve`, its short caches, and the
  host, origin and password checks. Responses never hold a secret, text of the
  configuration file or an error's own text (`explain`).
- `internal/web/` — the pages, as plain files in `static/`. The masthead, nav and
  footer are copied in each page: change all six. No build step, no
  inline script or style, and feed text only as text (`el` in `parts.js`).
- `internal/config/` — TOML loading and validation.
- `internal/render/` — departure rows to TC002 layouts.
- `internal/display/` — what the terminal and the API share to show departures: the
  board, and making text safe.
- `internal/termout/` — departures and stop lists to terminal text and
  JSON.
- `internal/fold/` — lowercase, unaccented text, shared by stop search
  and board names.
- `internal/suggest/` — what a mistyped name or search was meant to be.
- `internal/tomlout/` — TOML values for generated files, such as
  `config add` output and `systems` blocks.
- `internal/directory/` — systems by search or ID, from the catalog, the
  Mobility Database and Transitland, and their provider blocks.
- `internal/source/` — opening the provider a name refers to: a config
  block, a system or a provider type.
- `internal/configedit/` — changing the configuration file: adding or
  removing a board, changing a setting, tidying. Only `document.go` imports `go-toml/v2/unstable`.
- `internal/linediff/` — the lines that differ between two texts.
- `internal/fetch/` — one fetch of a board's departures for the terminal,
  with fallbacks.
- `internal/atomicfile/` — replacing a file in one step.
- `internal/logs/` — what log lines share: format, field names, lasting problems.
- `internal/recent/` — the systems and stops searches found, kept in the
  cache directory for shell completion.
- `internal/scheduler/` — polling, active and quiet hours, backoff,
  last-good cache.
- `internal/clockout/` — the scheduler output for the clock: renders boards
  and pushes them as apps, and removes boards that left the configuration.
- `docs/` — `ARCHITECTURE.md`, `rendering.md`, `PLAN.md` (roadmap only:
  no build log or history), and user guides too detailed for the README:
  `clock.md` (setting up the clock, layouts, and how it runs),
  `web.md`, `hosting.md`, `api.md`, `data.md`, `providers.md` and `transitland.md`.
- `CHANGELOG.md` — user-visible changes, Keep a Changelog format. Add an
  entry under `Unreleased` in the same change.

## Tooling

mise pins Go, just, golangci-lint and GoReleaser: `mise install`, then
`just` lists the commands. The `go` line in `go.mod` is the oldest Go that
importers may use, and CI's `oldest-go` job builds with it; mise pins the
newer version used for development. A change that adds a command, a tool or a
setting updates the `justfile`, `mise.toml`, `mise.local.toml.example` and the
README's table of recipes with it, and docs and messages to the maintainer give
the recipe where there is one. `just ci` runs CI's checks except
`just release-check` (the GoReleaser config), the `oldest-go` job and the
Docker job (`just docker-build`, then `just compose-check` and `just host-check`). After an intended layout change, `just golden` rewrites the renderer's golden files; review the
diff.

## Go conventions

Mirrors urbanist-atlas.

- **Standard library first.** Approved modules:
  - `github.com/urfave/cli/v3` — CLI and flags
  - `github.com/pelletier/go-toml/v2` — configuration
  - `github.com/google/go-cmp` — test diffs
  - `modernc.org/sqlite` and `github.com/pressly/goose/v3` — the database of
    `internal/accounts` and its migrations, and nowhere else
  - `github.com/go-chi/chi/v5` — the routes of `internal/hosting`, and nowhere
    else

  GTFS-RT is decoded from the protobuf wire format with `encoding/binary`
  (`pkg/transit/providers/gtfsrt/feed.go`), so no protobuf module is
  needed. Ask the maintainer before adding any other module.
- **Logging:** `log/slog` with an explicit `*slog.Logger`; JSON in
  production, text in development. Take the fields that lines share from
  `internal/logs`. A message is a short lowercase statement of what happened, and a
  problem that lasts is logged when it starts, changes and ends.
- **Errors:** stdlib `errors` and `fmt.Errorf("...: %w", err)`.
- **Config:** a TOML file for boards and providers; flags with `TIMETABLE_*`
  env-var fallbacks for process settings. `${NAME}` in clock and provider
  settings reads secrets from the environment. No viper.
- **Style:** golangci-lint v2 (`.golangci.yml`) is the single lint and
  format gate. US spelling (misspell enforces it).
- **Tests:** table-driven, `go-cmp` for diffs, fakes over mocks.
- **Module path:** `github.com/mjrossi/urbanist-timetable`.

## Comments

- A comment explains a non-obvious *why*: an invariant, a trade-off, or an
  external constraint (firmware rule, upstream API quirk). Code that reads
  clearly gets no comment.
- Delete comments that restate the code, narrate steps, or record history.
- Never assert another component's behavior unless a test pins it.
- Doc comments on exported identifiers stay, at one or two sentences.
- When you change code, fix or remove the comments it invalidates in the
  same commit.
