# Architecture

How the code is built today. The roadmap is in [PLAN.md](./PLAN.md), the
TC002 design rules are in [rendering.md](./rendering.md), and the security
model is in [SECURITY.md](../SECURITY.md).

## Data flow

```
config.toml ──▶ internal/config ──▶ internal/service: one provider per system, one runner per board

each tick, per board (internal/scheduler.Runner):
  in quiet_hours or outside active_hours ──▶ Output.Withdraw (once)
  otherwise:
    for each stop:  Provider.Departures ──▶ last-good cache, backoff
    ──▶ Snapshot (cached departures + health per stop) ──▶ Output.Publish

clock output (internal/clockout):
  Snapshot.Rows (transit.Filter ──▶ transit.Group) ──▶ render.TC002 ──▶ awtrix PushApp ──▶ clock

departures command, through internal/app, once or every --interval:
  a source and stops: source.Opener.Open: one [providers.NAME] block (config.File.Provider), else a catalog system,
                      else a directory ID (internal/directory.Resolve), else a type
  no source: the config's [[boards]] (App.Boards), building only the providers they use
  fetch.All, for each board, each stop:  Provider.Departures ──▶ transit.Filter ──▶ termout (transit.Group) ──▶ stdout

serve, which opens each provider once (App.OpenSaved) for the pages and the clock:
  browser ──▶ httpapi.Secure ──▶ internal/web (pages)
                             └─▶ internal/httpapi ──▶ 15 s cache ──▶ fetch.All, as above ──▶ JSON
  clock, if [clock] has an address ──▶ service.Live, which runs what is above
  a change in the browser ──▶ httpapi.Server ──▶ app.ChangeBoard, AddBoard, … ──▶ File.Save ──▶ reload.Watcher.Look
  config.toml, read every 5 s and on Look (reload.Watcher) ──▶ App.OpenSaved, keeping unchanged providers
      ├─▶ httpapi.Server.Set: requests under way keep the configuration they began with
      └─▶ service.Live.Apply: restarts the boards that changed, hides those that went

host, which runs no clock (internal/hosting):
  browser ──▶ httpapi.Secure ──▶ session ──▶ the account's limit ──▶ its own httpapi.Server, as above
  a change in the browser ──▶ app.CheckDocument ──▶ internal/accounts (SQLite)
```

The `departures` command does not use the scheduler: it has no last-good cache
and no backoff, and it ignores a board's clock settings. A stop that fails is a
warning while another stop on the board answers, and a board that fails is a
warning while another board answers; the command fails only when everything
does. Boards need no `[clock]`; the clock commands check for one with
`Config.RequireClock`.

The scheduler knows nothing about displays. It produces a `Snapshot` per
board and hands it to a `scheduler.Output`. A snapshot keeps each stop's
cached departures unfiltered, together with its health (`FetchedAt`,
`Failing`, `Partial`, `Usable`), so an output can decide how to show stale
data. `Snapshot.Rows(now)` filters and groups them, and drops the
predictions of a failing source, which are as old as its last good fetch.

Only `serve` and `host` listen on a port, on this computer unless `--listen` says
otherwise. Everything else makes outgoing requests only: to transit APIs and to
the clock. Only `config add`, `edit`, `remove`, `tidy` and the web app write the
configuration file. Besides it, the state file and the accounts of `host`
(`--database`), writes go only to the cache
directory (`--cache-dir`): GTFS schedules, the stop times read from them for
configured stops, the Mobility Database's feed list, and Transitland lookups of
directory IDs.

## Packages and what they may import

| Package | Owns | Imports (project) |
|---|---|---|
| `pkg/transit` | `Departure`, `Line`, `Provider`, `Query`, `PartialError`, `ScheduleError`, `Problem`, `Problems`, `ErrUnknownStop`, `StopNamer`, `StopTimezoner`, `StopLiner`, `StopLine`, `AddStopLine`, `CompareLines`, `Metered`, `Quota`, `Filter`, `Group`, `MatchesSearch`, `ModeForRouteType` | `internal/fold` |
| `pkg/transit/registry` | building providers by name from configuration: `Registry`, `Options`, `RegisterConfig` | `transit` |
| `pkg/transit/transittest` | the provider contract suite | `transit` |
| `pkg/transit/providers/<name>` | one data source each | `transit`, `registry`, `upstream` |
| `pkg/transit/internal/upstream` | what providers share for reading upstream APIs: a cache for loaded data (`Cache`), URL checks, HTTP redirects | none |
| `pkg/transit/providers` | the built-in registry, and `Open` | every provider, `transit`, `registry`, `catalog` |
| `pkg/transit/catalog` | embedded system entries (`systems/*.toml`), and what a provider block reads (`Identify`, `Resolve`, `Options`) | none |
| `pkg/awtrix` | typed AWTRIX NG HTTP client and payload types | none |
| `internal/render` | departure rows → TC002 `awtrix.Layout` | `transit`, `awtrix` |
| `internal/scheduler` | polling, backoff, last-good cache, active and quiet hours, `Snapshot`, the `Output` interface | `transit`, `logs` |
| `internal/display` | what every way to show departures shares: the answer for a board (`Board`), and safe, readable text (`Clean`, `NextText`, `LineNames`) | `transit` |
| `internal/termout` | departures and stop lists → aligned terminal text or JSON | `display`, `transit` |
| `internal/fold` | lowercase, unaccented text for stop search and board names | none |
| `internal/suggest` | what a mistyped name or search was meant to be | `fold` |
| `internal/tomlout` | TOML values for generated files | none |
| `internal/logs` | what log lines share: the format, the names of fields (`Board`, `Stop`, `System`, `Err`), and telling a lasting problem once (`Lasting`) | `transit` |
| `internal/recent` | the systems and stops searches found, kept in the cache directory for shell completion | `atomicfile` |
| `internal/directory` | systems from every directory: searching the catalog, the Mobility Database's feed list (cached a week) and Transitland's operators, and turning an ID into a system and its provider block (Transitland lookups cached a week) | `atomicfile`, `fold`, `suggest`, `tomlout`, `catalog`, `logs` |
| `internal/source` | opening providers by name: a configuration block, a system, or a type (`Opener`), and sharing the open ones (`Pool`) | `transit`, `config`, `directory`, `catalog`, `providers` |
| `internal/app` | what a user interface does, without showing it: opening systems (`App.OpenSource`, `OpenNew`), what to fetch for boards (`App.Boards`), helping stop searches (`RankStops`, `SuggestStops`), checking a new board's stops (`App.CheckStops`), and changing the configuration file: a change as data (`BoardChange`, `NewBoard`), what a page may not change (`Locked`), and reading and saving (`App.ReadForChange`, `File.Save`) | `transit`, `catalog`, `providers`, `atomicfile`, `awtrix`, `config`, `configedit`, `directory`, `fetch`, `fold`, `logs`, `scheduler`, `source`, `suggest`, `tomlout` |
| `internal/service` | running the boards of a configuration on its clock (`Clock`), also as it changes (`Live`) | `transit`, `awtrix`, `app`, `clockout`, `config`, `scheduler`, `logs` |
| `internal/httpapi` | the API that `serve` answers, its caches (`memo`, `pool`), the changes it saves (`Server.write`), and who may use it (`Secure`) | `transit`, `catalog`, `app`, `atomicfile`, `config`, `configedit`, `directory`, `fetch`, `display` (`Clean`, `NextText`), `logs` |
| `internal/accounts` | the accounts of a hosted site in SQLite, with their links, sessions and boards | nothing of ours |
| `internal/hosting` | a site with accounts: signing in with a link, devices, and one `httpapi.Server` for each account in use | `accounts`, `app`, `config`, `configedit`, `httpapi`, `logs` |
| `internal/reload` | noticing that a file changed, once two reads agree, or at once after a save (`Watcher`) | none |
| `internal/web` | the embedded pages, which use the API. There is no template: each page holds a copy of the masthead, nav and footer, and a test keeps them equal | none |
| `internal/configedit` | changing the configuration file as text, so comments stay: adding or removing a board (`Append`, `RemoveBoard`), changing settings (`Set`), ordering the file (`Tidy`), comparing what two files mean (`SameMeaning`), and hiding secrets in one for showing (`Mask`) | `transit`, `catalog`, `atomicfile`, `config`, `directory`, `fold`, `render`, `display`, `tomlout` |
| `internal/fetch` | one fetch of each board for the terminal and the API, with fallbacks and warnings, and checking the stops of a new board (`CheckStops`) | `scheduler` (`Source`), `display`, `transit`, `logs` |
| `internal/atomicfile` | replacing a file in one step | none |
| `internal/linediff` | the lines that differ between two texts | none |
| `internal/clockout` | the clock `Output`: snapshot → TC002 app → push or expire; cleanup of removed boards | `atomicfile`, `scheduler`, `render`, `awtrix`, `logs` |
| `internal/config` | TOML decoding, `${NAME}` expansion, validation, the file as written (`File`), with one block expanded (`File.Provider`), expanding a block from elsewhere (`ExpandSettings`), finding the provider each stop's `system` means (`systems.go`), what each setting does and its default (`settings.go`), monthly request estimates | `transit`, `catalog`, `render`, `awtrix`, `tomlout` |
| `cmd/urbanist-timetable` | CLI commands: flags, questions, and showing results | everything |

Rules, from [CLAUDE.md](../CLAUDE.md):

- Nothing past a provider imports a provider package. The scheduler,
  outputs, renderer and clock client see only `transit.Departure`.
- The scheduler imports no output: display policy, such as how stale data
  looks, belongs to the output.
- `internal/app` and `internal/service` know nothing of the command line: they
  return results and errors, and do not name commands.
- `pkg/` is importable by other projects; `internal/` is not.
- The API and the terminal do not use each other. What both need to show is in
  `internal/display`, and what both do in `internal/app`.
- Filtering happens in the core, not in providers.

`internal/layers_test.go` checks those about imports.

## Concurrency model

- `Server.Set` runs under the watcher's lock, for a change that it noticed or that a
  request saved. `Live.Apply` runs in a goroutine of its own, which skips to the newest
  configuration, so that a save does not wait for the clock.
- Requests that change the configuration take turns, and each names the version it
  was made from (`If-Match`).
- `Live.Apply` stops a board's runner, and the cleanup, before it starts another, since
  two would push the same app or write the same state file. A clock that does not
  answer holds it up for at most 5 s.
- `clock run` starts one `scheduler.Runner` per board (`scheduler.RunAll`). Each
  runner ticks on its own `time.Ticker` and owns its per-source state, so
  that state needs no lock. A snapshot shares the cached departure slices
  with the runner; a refresh replaces a slice rather than changing it, and
  `Snapshot.Rows` copies before it changes anything.
- All runners share one output. `clockout.Output` keeps when the app
  of each board's last push leaves the clock by itself, under a mutex.
- Within a tick, a board refreshes its due sources at the same time, each
  touching only its own state.
- Each provider is built **once** for a configuration. Boards that name the same system
  share the instance, and with it its caches. Providers must therefore be safe for
  concurrent use; `transittest.Run` calls them from several goroutines, and
  CI runs tests with `-race`.
- In `serve` and `host`, a `source.Pool` has one provider for each system and its
  settings, whatever section, account or search asks for it. It stays open while
  something holds it: the configuration's boards (`app.Saved`, until the next one takes
  its place) or a search of the last 15 minutes (`App.Holding`). `host` also holds every
  system that it offers, from its start (`App.Preload`).
- Every system opened by name or from a configuration goes through `app.App`. What
  may differ between places that run it is data there: `App.Env` finds the agencies'
  keys, and `App.Rules` limits the systems and refuses a file's own sections and clock settings. Every
  command uses the environment and no rules, and the clock cannot be run with any.
- On a hosted site, a request passes `httpapi.Secure` (the site's own name, other
  websites), then the session check, then its account's limit, and reaches the
  `httpapi.Server` of that account. Accounts share the `App`, and with it open
  systems and their caches. Each has its own boards, answers and searches, which are
  dropped 30 minutes after its last request. What it saves must pass
  `app.CheckDocument`, and replaces only the text that was read.
- Shared caches inside providers let boards on the same feed share one
  download:

  | Provider | Cached | TTL | After a failure |
  |---|---|---|---|
  | `gtfsrt` | schedule zip, in memory and, with a cache directory, on disk | 24 h, or until the schedule's last day ends, then a conditional request on disk; hourly while today is outside its dates, once the server has answered 304 | keep last, retry in 15 min; a new process uses an expired file and reports the failure |
  | `gtfsrt` | each realtime feed | 15 s | failure cached for 15 s too |
  | `gtfsrt` | stop times of each stop asked for, in memory and, with a cache directory, on disk | as long as the schedule; stops first asked within 100 ms share one scan of `stop_times.txt`, and a stop asked for during a scan that covers it waits for that scan; a board's sources refresh at once, so its stops share a scan too | realtime only, partial result; scan retried in 15 min |
  | `metrolisboa` | stations | 24 h | keep last, retry in 15 min; with none yet, retry next poll |
  | `metrolisboa` | destinations | 24 h | keep last, retry in 15 min |
  | `metrolisboa` | each line's wait times | 15 s | not cached |
  | `metrolisboa` | OAuth token | until 1 min before expiry | refetched on 401 once |
  | `tfl` | each stop's arrivals | 30 s, the API's `max-age` | not cached |
  | `tfl` | each stop's name | 24 h | retry in 15 min |
  | `carrismetropolitana` | lines | 24 h | keep last, retry in 15 min |
  | `carrismetropolitana` | stop list (search only) | process lifetime | not cached |
  | `transitland` | each stop's departures, for the widest window asked for | `refresh_interval` (5 min) | failure cached for 10 s, so boards share it; the scheduler backs off |

  Every row except the token and stop list uses `upstream.Cache`
  (`pkg/transit/internal/upstream`), which is single-flight: one download
  per resource at a time, and other callers wait for it. Times end a second
  early there, so a poll due exactly then loads even if its tick is early. Once a `gtfsrt`
  schedule exists, its daily refresh runs in a background goroutine
  detached from the poll's context, and callers keep using the previous
  schedule. A schedule downloaded before it starts waits on disk while the
  one in force is used. Concurrent token fetches are harmless, so they are
  not deduplicated.
- `transitland` caches departures, not just reference data, because every
  request counts against a monthly quota. It fetches one `refresh_interval`
  beyond the window and windows the cached result at each poll's
  `Query.Now`, so boards keep their own poll interval. Providers with a
  quota implement `transit.Metered`; `Config.QuotaUses` estimates
  their requests and adds up the blocks with the same `Quota.Account`;
  `config validate` and `clock run` warn above the quota. An answer from the cache
  looks fresh to the scheduler, so `refresh_interval` is at most 10 minutes.
  A prediction shown as live is at most that plus one `poll_interval` old,
  since the next fetch waits for a poll. A failed fetch is
  only an error, and the scheduler reuses its own last good data.
  Transitland filters by scheduled time, so to keep late
  vehicles the provider asks from 30 minutes back, in the agency's zone, and
  an hour more at both ends, because service days' clocks differ by an hour
  around a daylight saving change. It learns the zone's offset from answers
  with a scheduled departure, so requests before the first use `next`,
  without the lookback.
- The process stops on `SIGINT` or `SIGTERM`: the root context is canceled,
  runners return, and a canceled fetch counts as neither a success nor a
  failure.

## Time

- Providers compute windows from `Query.Now`, never the wall clock, so tests
  are reproducible. A provider's own `clock` field is used only where no
  query exists: stop search and OAuth token expiry.
- A runner takes `now` in the board's location (its `clock.timezone`, else
  `timezone` in `[clock]`, else `TZ`). The location only affects
  `active_hours` and how "Next 5:42" is written; departures are absolute times. `quiet_hours` always follow
  the `timezone` in `[clock]` (`config.Config.Quiet`).
- Minutes are computed from absolute times at render time, so cached data
  stays accurate between fetches.

## Failure semantics

| Situation | What happens |
|---|---|
| A provider returns an error | That source backs off: `poll_interval × 2^failures`, at most ×64 and at most 10 min. The warning is logged when it starts and changes, and every failure at debug level; `departures fetched again` marks its end. |
| A key is not set | `File.ConfigForClock` fails only for a variable of `[clock]`. A system that lacks one is read from its schedule alone, where it has one; else each fetch for it fails, and only its boards stay off. |
| A source's last refresh failed, but its last good data is younger than `keep_old_for` (default 10 min) | The snapshot keeps the cached departures and marks the source `Failing`. The clock shows them schedule-only (no live marker), because their predictions are as old as the last good fetch. |
| Every source is failing with nothing younger than `keep_old_for` | Nothing is published, which is logged when it starts. The app's `lifetimeMs` (default 3 × `poll_interval`) removes it from the clock instead of showing "No departures". |
| No source on a board has departures left in the window | The runner asks each for the next day (`transit.Next`) and the clock shows "Next 5:42". The answer is kept until that departure has left, and forgotten when the window fills again or when a fetch reaches its time without it, such as a canceled trip. After a look-ahead that finds nothing, fails, or finds a departure the board's own fetch reached without returning, it waits 15 min. A failed look-ahead does not count as a failed fetch. |
| A provider returns departures with a `*transit.PartialError` (such as one of several feeds failing) | The departures are used. The problem is logged when it starts and changes (`departures incomplete`) and when it clears (`departures complete again`), not on every poll. |
| An upstream server answers with an HTTP error | The provider wraps a `*transit.Problem` (status, title, the URL that answered and, after a redirect, the URL first asked, both without their query, hint, retryable) in its error, from `transit.NewProblem` with its own hint where it knows better. Its RFC 9457 type is always `about:blank`: the HTTP status alone describes it, and nothing would read a type URI. For that type the RFC asks that the title be the status's phrase, so what is particular to the source goes in the detail and hint. Logs carry its fields under `problems`; the terminal tells it as a sentence under the board and in warnings, naming the host first asked too when a redirect led to another; `--json` lists it in `problems`. |
| The service stops | Every push carries `lifetimeMs` with `lifetimeExpiry: remove`, so the app leaves the clock. |
| Outside `active_hours`, or in `quiet_hours` | No provider calls, and in `quiet_hours` no cleanup attempts. The board is withdrawn once; on the clock the app expires at once (see "Removed boards"). A failed withdrawal is retried until the app's lifetime has passed. A runner that starts then sends nothing, because it has pushed nothing to withdraw. |
| A board is removed from the configuration | At the next start, `clockout.Cleanup` compares the configured boards with the names in the state file and calls `awtrix.Client.ForgetApps`, retrying until the clock answers: after 1 min, doubling up to 1 h. See below. |
| The clock reboots | Pushed apps live in its RAM; the next tick pushes again. |
| Pushing to the clock fails | Logged when it starts and, as `board shown`, when it ends; the next tick retries. |

## Removed boards

The clock keeps an app's name in its saved rotation after the app expires or
is deleted, and lists it as "no data". Only rewriting the whole rotation
(`PUT /api/v1/apps/order`) removes it, and the clock does not record who
pushed an app. So the service keeps its own record, the state file
(`--state`): the clock's address and the names of the boards it may have
pushed there. A removed board stays in the file until the clock has
forgotten it, so a restart resumes the cleanup. Names recorded for another
address are dropped, which is logged.

Neither this cleanup nor hiding a board uses
`DELETE /api/v1/apps/{name}`, which also erases the source of a script with
that name. A pushed app is replaced by one that expires after 1 ms instead
(`ExpireApp`), which cannot touch a script.

`ForgetApps` leaves the place of a name that belongs to a script or built-in
app. It asks `GET /api/v1/apps/script/{name}` as well as reading the app
list, because a pushed app hides a script of the same name there. Built-in
apps are hidden the same way and have no such lookup, so their names are
listed in the code. Before
rewriting the rotation it checks that the list is plausible (slots without
gaps, a built-in app); if any answer is doubtful it writes nothing and the
cleanup is retried. It writes even an unchanged rotation, because after a
507 the clock uses an order it has not saved. A change made in the web UI
between reading and writing would be lost.

## Configuration shape

What only the clock uses is under `clock`: `[clock]` holds its address,
`timezone` and `quiet_hours`, and a board's `clock` (`config.BoardClock`) when
it is polled and shown (`poll_interval`, `active_hours`, `timezone`,
`keep_old_for`) and how it looks. `long_waits` is for the
terminal and the web app. Both show times in the stops' zone, as providers give it
through `transit.StopTimezoner`, not in `timezone`.
A `[[boards]]` entry holds what the board is: its name, `window`, `per_row`
and stops. A board with one stop has its settings directly (`config.Board`
embeds a `Stop`); loading moves them into `Board.Stops`, so nothing past
`internal/config` sees the difference. `BoardClock.Render` turns them into `render.Options`, and
`render.Options.Validate` owns their allowed values.

## Provider resolution

While loading, `Config.resolveSystems` points each stop at a block: the one its
`system` names, else the one for that verified system under another name, else
a new one for the verified system, with `${NAME}` references for its keys.
Several blocks for one system, none with its name, is an error. A directory ID
is not looked up here, so the clock can start while a directory is down.

A block becomes a provider in `catalog.Resolve`, and
`providers.Open` resolves and builds one in a single call:

1. `system = "ID"`: the catalog entry's provider and options, overlaid with
   the block's other keys. The entry's `required_options` must be present.
   For a bare system ID on the command line, the entry's required and
   optional options are read from the environment as `<ID>_<OPTION>`, or by the
   entry's own names (`env_names`).
2. Otherwise `type = "..."` names the provider.
3. Otherwise a block with `static_url` or `realtime_urls` is `gtfsrt`.
4. Otherwise NAME is the catalog system, or else the provider type.

The options are decoded strictly (`catalog.Options.Decode`), so a
mistyped key is an error that names the key but not its value.

## Adding things

- A city or agency: usually configuration only; see
  [CONTRIBUTING.md](../CONTRIBUTING.md).
- A provider: a package under `pkg/transit/providers/` that passes
  `transittest.Run`; see CONTRIBUTING.md for the rules.
