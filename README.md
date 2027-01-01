# Urbanist Timetable

[![CI](https://github.com/mjrossi/urbanist-timetable/actions/workflows/ci.yml/badge.svg)](https://github.com/mjrossi/urbanist-timetable/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/mjrossi/urbanist-timetable)](https://github.com/mjrossi/urbanist-timetable/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/mjrossi/urbanist-timetable.svg)](https://pkg.go.dev/github.com/mjrossi/urbanist-timetable/pkg/transit)
[![License](https://img.shields.io/github/license/mjrossi/urbanist-timetable)](./LICENSE)

> Your next departure, wherever you look.

Live public transit departures in your terminal, in a web browser, or on an
[AWTRIX NG](https://github.com/Blueforcer/awtrix-ng) pixel clock (Ulanzi
TC002), for any agency that publishes a GTFS schedule.

Which setup do you want?

| You want | Use | You need |
|---|---|---|
| Departures in a terminal | [`departures`](#in-your-terminal) | Linux, macOS or Windows. No account, and no configuration for most agencies |
| Departures in a browser on your computer | [`serve`](#in-a-web-browser), in the same program | The same |
| A departure board on a monitor, a tablet or a wall screen, or on every device at home, with or without a clock | [`serve` with Docker](docs/web.md#on-a-nas-or-home-server) or [on Linux](docs/web.md#on-linux-without-docker) | A machine that stays on, such as a NAS or a Raspberry Pi |
| Only a pixel clock, and no web page | [`clock run` with Docker](#on-a-pixel-clock) | The same, and a TC002 with AWTRIX NG. No Home Assistant, MQTT or open ports |
| A site on the internet where people you invite keep their own boards | [`host`](docs/hosting.md) | A server with HTTPS. The guide uses Fly.io, which costs money |
| Departures in your own Go program | [The library](#use-it-from-go) | Go |

A companion to [*The Urbanist Lexicon*](https://mjrossi.com/blog) and
[*Urbanist Atlas*](https://urbanistatlas.com).

```
$ urbanist-timetable departures bart EMBR --limit 3
Embarcadero                                   22:44 PST
Green-S  OAK Airport / SF / Daly City           2 22 41
Blue-N   SF / OAK Airport / Dublin/Pleasanton   3 22 42
Red-S    SF / SFO Airport / Millbrae            5 24 44
```

On the clock, each board shows one line and direction, like a platform sign: the
destination on top, then the line color (or bus number) and minutes until
the next departures. Live predictions are bright with an amber dot;
schedule-only times are dimmed. Add a board per direction and the clock
rotates through them. A `rows` layout fits two lines or directions on one
screen instead, and a `grid` layout the next departure of up to four lines.

> **Status:** early, and running on a real TC002. Any agency that
> publishes a GTFS schedule works, with live predictions where it also
> publishes GTFS-Realtime; `agencies` finds it by name or city.
> Only the 52 × 16 TC002 is supported on the clock. What comes next is in
> [`docs/PLAN.md`](./docs/PLAN.md).

## In your terminal

Install a release binary for Linux, macOS or Windows, one of:

```bash
mise use -g github:mjrossi/urbanist-timetable    # with mise
go install github.com/mjrossi/urbanist-timetable/cmd/urbanist-timetable@latest
```

or download an archive from
[Releases](https://github.com/mjrossi/urbanist-timetable/releases). Each
archive has build provenance:
`gh attestation verify ARCHIVE -R mjrossi/urbanist-timetable`. Then:

```bash
urbanist-timetable agencies mta               # find your agency's system
urbanist-timetable stops mta-subway times sq  # find a stop ID in it
urbanist-timetable stops mta-subway 127       # its platforms, one per direction
urbanist-timetable departures mta-subway 127N # its next departures
urbanist-timetable departures mta-subway 127N --lines 1,2,3 --watch
```

Systems that need no key work without a configuration file. For one that does,
set its variables, which `systems ID` names (such as `CTA_API_KEY`). Without its
key, a system shows its timetable if it has one. Every result's ID works this
way, verified or not (`departures mdb-2929 3801`). Feed URLs work directly too:

```bash
urbanist-timetable departures --static https://example.org/gtfs.zip \
  --realtime https://example.org/tripupdates.pb STOP_ID
```

Leave out `--realtime` for an agency that publishes only a schedule.

To see the same stops without typing them each time, save them as boards.
`urbanist-timetable config add` asks for an agency or city, lets you pick
a system from the same search as `agencies`, searches for your stop
and writes `~/.config/urbanist-timetable/config.toml`; after that,
`departures` with no arguments shows every board, and `departures NAME` one
of them. `config add --system mta-subway --stop 127N` does the same
without questions, and `--system` takes a search result's ID too. For an agency
that the search does not find, give the addresses of its feeds: with
`--static` and `--realtime`, or when asked. A board
in the file looks like this:

```toml
[[boards]]
name = "uptown"
system = "mta-subway"
stop = "127N"
lines = ["1", "2", "3"]
```

Run `config add` again for another board. It goes at the end of the file. A
system that is not [verified](#systems) also gets a `[providers]` section with
its feeds, before the boards. The rest of the file, comments included, is left
as it was. When the file has a clock's address, it also asks for the board's
[layout](docs/clock.md#layouts) there, and `--layout` sets it without asking.

The clock shows the same boards, but a terminal needs no `[clock]`.

Schedules are downloaded once a day into your cache directory (`--cache-dir`;
`off` turns it off), so later commands are quick. One that has ended and
that no command has used for a week is deleted;
`urbanist-timetable cache clear` deletes them all. `--json` prints JSON for
scripts; its shape may change before 1.0. Times marked `*` are from the
schedule, without a live prediction.

Times are the stop's own, with its zone: `Harvard  11:49 EST`. When a board's
stops are in different zones, or a stop's zone is unknown, they are in yours.

Waits of an hour or
more show the time of departure, such as `13:04`, and the first one on
another day names it, such as `Sat 08:05`. For minutes
instead, set `long_waits = "minutes"` at the top of the configuration, or
`TIMETABLE_LONG_WAITS=minutes`, or pass `--long-waits minutes`.

When a server refuses or fails a request, the board still shows what it
could, and says why below it:

```
Some data could not be loaded.
gtfspublic.metrarr.com refused access (403 Forbidden). Check the key and headers the source needs.
```

With `--json`, each board's `problems` lists these as
[RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problem details
(`title`, `status`, `detail`, `instance`) with a `hint` and `retryable`;
`type` is always `about:blank` and so left out. `instance` is the URL that
answered; after a redirect, `requested` is the URL first asked. Both leave
out credentials, the query and the fragment.

Tab completion of commands, systems and sources is available for bash, zsh,
fish and PowerShell; `urbanist-timetable completion --help` shows how to turn it on.
It also offers the systems and stop IDs that `agencies` and
`stops` found, so `departures mta-subway <TAB>` lists the stops you
looked up there; they are kept in the cache directory.
`urbanist-timetable config example` prints a configuration that explains
every setting.

## In a web browser

```bash
urbanist-timetable serve
```

Then open <http://127.0.0.1:8080>. "Find a stop" finds any stop and saves it as a
board, and "Settings" changes boards. They are the same ones as in the terminal.

Only the computer it runs on can open it. Run it on a NAS or home server, and it is
your own departure board: for every phone and laptop at home, for a
[monitor or wall screen](./docs/web.md#on-a-wall-screen) with the stops you choose,
and for a pixel clock too:

```bash
curl -fO https://raw.githubusercontent.com/mjrossi/urbanist-timetable/main/compose.yaml
docker compose up -d
```

[docs/web.md](./docs/web.md) covers that, a password, a proxy and access from
outside. To run a site where several people keep their own boards, see
[docs/hosting.md](./docs/hosting.md).

## On a pixel clock

You need a TC002 with AWTRIX NG 1.2.2 or later on your network, and Docker
on a machine that stays on, such as a NAS. You can set it up in the browser with
[the web app](./docs/web.md#on-a-nas-or-home-server), which runs the clock too. For
the clock alone, without a port or a page:

```bash
docker run --rm ghcr.io/mjrossi/urbanist-timetable:latest config example > config.toml
# set clock.url, add your boards, then:
docker run -d --name urbanist-timetable --restart unless-stopped \
  -v "$PWD/config.toml:/config/config.toml:ro" -v timetable-data:/data \
  ghcr.io/mjrossi/urbanist-timetable:latest
```

As it ships, the example shows two boards from the `demo` provider, so
you can see the display working first. [`docs/clock.md`](./docs/clock.md)
walks through the setup step by step, with Docker Compose, and explains
the layouts, when boards are shown, and how the service behaves. If
nothing appears, see [troubleshooting](./docs/clock.md#troubleshooting).

Before 1.0, a minor version may change the configuration, so pin a
[minor version's tag](./docs/clock.md#setup) rather than `:latest`. To upgrade, read the
[changelog](./CHANGELOG.md) and then change the tag.

## Questions

**Does my clock work?** Only the Ulanzi TC002 (52 × 16) works for now. The
TC001 and other 32 × 8 clocks don't.

**Does it run on the clock?** No. Schedules are zip files that can run
to tens of megabytes, and merging them with realtime feeds is too much
work for the clock. The container fetches them and pushes each board to
the clock over HTTP, as an app in its rotation.

**Does it need Home Assistant or MQTT?** No. It talks to the clock's
HTTP API directly, and it works next to whatever else pushes apps.

**Why are some times dimmed?** Bright times with an amber dot are live
predictions. Dimmed times come from the schedule, because the agency
publishes no realtime feed for that trip or the feed is failing.

**How do I find my agency and stop?** `agencies` with the
agency's name or city, then `stops` with that system's ID and
words from the stop's name. At a terminal, `config add` asks for both
and writes the configuration; elsewhere, pass `--system` and `--stop`.

**My agency isn't found or gives no departures.** Open an
[issue](https://github.com/mjrossi/urbanist-timetable/issues/new/choose)
with the system and stop IDs. Many problems come from the feed itself, and
the issue form asks for what's needed to tell which.

## Commands

```bash
urbanist-timetable departures SYSTEM STOP...    # next departures; see --help for filters
urbanist-timetable stops SYSTEM WORDS           # find stop IDs
urbanist-timetable agencies WORDS               # find an agency's system by name or city
urbanist-timetable systems ID                   # print a system's block for config.toml
urbanist-timetable systems                      # list the verified systems
urbanist-timetable config add                   # add a board to the configuration, creating it if needed
urbanist-timetable config show [BOARD]          # list the settings, their values and what they do
urbanist-timetable config edit [BOARD]          # change settings by answering questions
urbanist-timetable config remove BOARD          # take a board out
urbanist-timetable config tidy                  # put it in order
urbanist-timetable config validate              # check the configuration
urbanist-timetable config example               # print an example that explains every setting
urbanist-timetable cache clear                  # delete cached GTFS schedules, the feed list and remembered searches
urbanist-timetable serve                        # the web app, and the clock if the file has one
urbanist-timetable clock run                    # poll and push until stopped (the image's default)
urbanist-timetable clock preview [--board NAME] # fetch once, print rows and payload
urbanist-timetable clock preview --push         # ...and push it to the clock once
urbanist-timetable clock preview --json         # print only the payload
urbanist-timetable host                         # a site for people you invite; see docs/hosting.md
urbanist-timetable host invite NAME             # make a link that signs a device in
urbanist-timetable host accounts                # list the accounts; also host sign-out, delete and backup
urbanist-timetable completion SHELL             # tab completion for bash, zsh, fish or pwsh
```

SYSTEM is an ID from `agencies` or `systems`, or a `[providers.NAME]`
section in the configuration.

Global flags: `--config` (`TIMETABLE_CONFIG`, default
`~/.config/urbanist-timetable/config.toml`, or under `$XDG_CONFIG_HOME`; in the
image, `/config/config.toml`), `--cache-dir` (`TIMETABLE_CACHE`, default
your user cache directory; in the image, `/data/cache`), `--log-format json|text`
(`TIMETABLE_LOG_FORMAT`, default `text` at a terminal and `json` otherwise),
`--log-level debug|info|warn|error` (`TIMETABLE_LOG_LEVEL`), and `--version`,
which prints the release version. Logs go to stderr. GTFS schedule downloads,
which can take a while on a first run, are logged at `info`; at `debug`,
`departures` also logs how long each stop took.

## Configuration

Commands manage the file, `~/.config/urbanist-timetable/config.toml` unless
`--config` names another:

- `config add` adds a board, and creates the file with the first one.
- `config show` lists the boards and the settings for the whole file, and
  `config show BOARD` every setting a board can take, each with its value or
  default and what it does.
- `config edit` lists the same settings and changes the ones you pick. It checks
  each answer, and searches for stops as `add` does.
- `config remove BOARD` takes a board out, and offers to take out a
  `[providers]` section that no other board uses.
- `config tidy` puts the file in order without changing what it means.

`edit`, `remove` and `tidy` show the difference and ask before saving. `edit` and
`remove` leave the rest of the file as it is, and `tidy` keeps every comment.
`--stdout` prints the result instead, for a file that is mounted read-only. They
write the name of an environment variable in place of a key or password that
they recognize.

To edit it yourself, see [`config.example.toml`](./config.example.toml). In
short: a `[[boards]]` entry per board, with its `system`, `stop` and filters, or
several `[[boards.stops]]`; an optional `long_waits`; and
for a clock, `[clock]` with its address, `timezone` and `quiet_hours`, and
each board's `clock` settings, such as its `active_hours` and
[layout](./docs/clock.md#layouts). A `[providers.NAME]` section is only for
what the tool does not know, such as the feeds of an agency without a
[verified system](#systems). `${NAME}` in the
`[clock]` and `[providers.*]` settings is read from the environment, so
keys and passwords can stay out of the file.

## Systems

An agency publishes the data; a system is one schedule with its realtime
feeds, and an agency may run several (MTA runs the subway, LIRR and more);
a stop belongs to one system. `agencies` finds an agency's systems
by its name or city. These are verified: checked against their live feeds, with short
IDs and any settings their feeds need:

| System | Agency | City | Modes |
|---|---|---|---|
| `metro-lisboa` | Metro de Lisboa | Lisbon | metro (needs a free API key) |
| `carris-metropolitana` | Carris Metropolitana | Lisbon | bus |
| `tfl` | Transport for London | London | metro, rail, tram, bus, ferry (optional API key) |
| `mta-subway` | MTA | New York | metro |
| `mta-bus-manhattan` | MTA | New York | bus (needs a free API key, one for all six) |
| `mta-bus-bronx` | MTA | New York | bus (needs a free API key, one for all six) |
| `mta-bus-brooklyn` | MTA | New York | bus (needs a free API key, one for all six) |
| `mta-bus-queens` | MTA | New York | bus (needs a free API key, one for all six) |
| `mta-bus-staten-island` | MTA | New York | bus (needs a free API key, one for all six) |
| `mta-bus-company` | MTA | New York | bus (needs a free API key, one for all six) |
| `bart` | BART | San Francisco Bay Area | metro |
| `mbta` | MBTA | Boston | metro, tram, bus, rail, ferry |
| `cta` | CTA | Chicago | metro, bus (needs a free API key) |
| `hsl` | HSL | Helsinki | metro, tram, bus, rail, ferry |

In `config.toml`, boards name them: `system = "mta-subway"`. Keys are read
from the environment, from the variables `systems ID` names. To change a
system's settings, add a section for it, whose settings override the
system's:

```toml
[providers.cta]
api_key = "${MY_CTA_KEY}"
```

Verified IDs name the agency, and the system when the agency runs more
than one: `hsl`, or `mta-subway`. Other systems have the IDs of the
directory they come from: Mobility Database IDs such as `mdb-2929` or
`tld-716`, and Transitland feed IDs such as `f-eyc-cp`. Where a directory
lists a verified system, search shows the verified one.

## Providers

| Provider | Covers | Key | Data license |
|---|---|---|---|
| `carrismetropolitana` | Carris Metropolitana buses, Lisbon metropolitan area | None | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/), © Carris Metropolitana |
| `metrolisboa` | Metro de Lisboa, all four lines | Free OAuth client from the [API Store](https://api.metrolisboa.pt/store/) | [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/), © Metropolitano de Lisboa |
| `tfl` | Tube, DLR, Overground, Elizabeth line, Tram, buses and river buses in London | Optional free app key from the [API portal](https://api-portal.tfl.gov.uk/) | Powered by TfL Open Data ([OGL v2.0, TfL version](https://tfl.gov.uk/corporate/terms-and-conditions/transport-data-service)) |
| `gtfsrt` | Any agency with a GTFS schedule, GTFS-Realtime TripUpdates, or both, configured by URL | Depends on the agency | The agency's |
| `transitland` | Thousands of agencies through [Transitland](https://www.transit.land/), schedule and realtime merged | Free API key; requests count against a monthly quota | The agency's; Transitland's terms apply |
| `demo` | Generated departures for testing the display | None | — |

`config add` and `systems ID` write this section for you from the
[Mobility Database](https://mobilitydatabase.org/) or Transitland. By
hand:

```toml
[providers.myagency]
static_url = "https://example.org/gtfs.zip"
realtime_urls = ["https://example.org/tripupdates.pb"]
```

Either URL may be left out, for an agency that publishes only a schedule
or only realtime. [`docs/providers.md`](./docs/providers.md) explains each
provider's settings: what `gtfsrt` does with each feed, setting up Metro
de Lisboa's keys, and the demo. `transitland` needs a free API key, and
every request counts against a monthly quota: see
[`docs/transitland.md`](./docs/transitland.md).

## Use it from Go

The packages under `pkg/` are importable and need Go 1.26. They use only
the standard library, except `catalog`, which reads TOML, and `providers`,
which uses `catalog`.

| Package | For |
|---|---|
| `pkg/transit` | The departure model, the `Provider` interface, `Filter` and `Group` |
| `pkg/transit/providers` | `Open`: a provider from a system or type name |
| `pkg/transit/providers/gtfsrt` | Any agency with a GTFS schedule, GTFS-Realtime, or both, from its URLs |
| `pkg/transit/catalog` | The verified systems |
| `pkg/transit/transittest` | The contract suite for a provider of your own |
| `pkg/awtrix` | A typed client for AWTRIX NG clocks |

```go
p, err := providers.Open("bart", map[string]any{"system": "bart"})
if err != nil {
	return err
}
now := time.Now()
deps, err := p.Departures(ctx, transit.Query{StopID: "EMBR", Now: now, Window: time.Hour})
if err != nil {
	return err
}
for _, row := range transit.Group(deps, 0, 3) {
	fmt.Println(row.Line.ShortName, row.Headsign, row.Departures[0].MinutesUntil(now))
}
```

[`examples/departures`](./examples/departures) is a complete program. Before
1.0, a minor version may break the API.

## Development

```bash
mise install     # Go, just and the other tools in mise.toml
just             # list commands
just ci          # lint, test, build the example importer, validate the example config
```

| Command | Does |
|---|---|
| `just run [config]` / `just preview [config]` | `clock run` or `clock preview` against `config.toml` with text logs |
| `just serve [config]` | The web app at <http://127.0.0.1:8080>, and the clock if the file has one. `just serve config.example.toml` tries it with generated departures |
| `just host [systems]` / `just host-invite NAME` | The site with accounts at <http://localhost:8080>, and a link to join it. Use Chrome or Firefox: Safari stays signed in only over HTTPS |
| `just build` | Builds `bin/urbanist-timetable` |
| `just test` / `just lint` / `just fmt` | Tests with the race detector; lints the code and the workflows; formats |
| `just vuln` | Looks for known vulnerabilities in the code and its modules |
| `just golden` | Rewrites the renderer's golden files after an intended layout change |
| `just catalog-check` | Checks every verified system against its live feeds |
| `just example` | Builds the example importer, a module of its own |
| `just release-check` | Validates the GoReleaser config and builds a snapshot |
| `just docker-build` / `just docker-run [config]` / `just docker-serve [config]` | Builds the image; runs the clock, or the web app, in it against `config.toml`. The folder is mounted read-only |
| `just host-check` | Checks the site with the local image: joining, keeping boards, and putting a backup back |
| `just compose-up` / `just compose-down` / `just compose-check` | Starts and stops `compose.yaml` with the local image; checks that it starts, saves a change and keeps it |
| `just site-status` / `just site-logs` | The [hosted site](./docs/hosting.md)'s machine, its checks and what `/healthz` answers; follows its log |
| `just site-console` / `just site-sql [QUERY]` | A shell on its machine; its database in a SQL shell, or one query, read-only |
| `just site-accounts` / `just site-invite NAME [--again]` | Who has an account there; invites someone, or makes another link |
| `just site-sign-out NAME` / `just site-delete NAME` | Signs out all of someone's devices; deletes an account and its boards, after asking |
| `just site-backup` | Runs the backup workflow now |
| `just site-deploy` / `just site-rollback TAG` | Deploys `main` now, for a fix that cannot wait for a release; deploys an earlier image, such as `0.15.0` or `sha-XXXXXXX`. Both ask first |
| `just release VERSION` | Checks that `main` is ready, then tags and pushes, after asking |

Secrets for local runs go in `mise.local.toml` (gitignored); copy
[`mise.local.toml.example`](./mise.local.toml.example). `just
catalog-check` reads each system's keys from the variables that `systems ID`
names, skips systems whose keys are not set, and uses optional keys such as
`TFL_APP_KEY` when set.

See [`docs/ARCHITECTURE.md`](./docs/ARCHITECTURE.md) for how the code fits
together, [`CLAUDE.md`](./CLAUDE.md) for conventions,
[`CONTRIBUTING.md`](./CONTRIBUTING.md) for adding a city or provider, and
[`SECURITY.md`](./SECURITY.md) for the security model and reporting.

## License

Code is licensed under the [Apache License 2.0](./LICENSE). Transit data
belongs to its publishers and keeps their licenses: see
[`docs/data.md`](./docs/data.md) for what that asks of you, and
[`NOTICE`](./NOTICE) for data included in this repository.
