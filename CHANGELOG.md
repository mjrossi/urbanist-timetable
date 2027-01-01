# Changelog

User-visible changes to Urbanist Timetable. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions
follow [Semantic Versioning](https://semver.org/); before 1.0, a minor
version may break configuration.

## [Unreleased]

## [0.15.0] - 2027-01-01

### Breaking

- Destinations can read differently. They now come from `stop_headsign` where a schedule
  gives it, so a Brown Line train into Chicago's Loop says "Loop", not "Kimball". If a
  board filters by `destinations` or has `labels` with the old text, change them to what
  `departures` shows now.
- Log messages and fields have new names. If you search or alert on them: the field
  `source` is now `stop`, with its system, such as `bart:EMBR`, durations read as `1m30s`,
  and for example "fetch departures" is "departures not fetched", "source recovered" is
  "departures fetched again", and "publish" is "the clock did not take the board".

### Added

- `host` runs a site where people you invite keep their own boards. `host invite NAME`
  makes a link that signs a device in, and `host accounts`, `sign-out`, `delete` and
  `backup` manage it. `serve` stays as it is, for one household.
  [docs/hosting.md](./docs/hosting.md) sets it up on Fly.io, with nightly backups.
- New York's buses, with live times: `mta-bus-manhattan`, `mta-bus-bronx`,
  `mta-bus-brooklyn`, `mta-bus-queens`, `mta-bus-staten-island` and
  `mta-bus-company`. All read one free key from `MTA_BUSTIME_KEY`.
- The web app says when a board's live times are more than a minute old, also when the
  agency's feed has stopped changing. The API gives their time as `as_of`.
- The web app shows in the search which systems need a key that is not set, gives the
  steps to add it on a stop's page and after saving, and lists in Settings the keys
  that your boards use, as set or not set.
- `shared_realtime` in a `[providers]` section leaves out the trips of other systems, for
  a live feed that several systems share.
- In the web app, the message after saving or removing a board closes by itself, unless
  it says what is left to do.
- In the library, `Departure.AsOf` is when a prediction was made, and
  `transit.ScheduleError` says when a timetable starts or ended.

### Changed

- A key that is not set no longer stops the whole clock, or changes to other boards.
  The boards that need it show the timetable, or stay off the clock when that needs the
  key too. A variable of the clock's own, such as its password's, is still needed.
- Logs are easier to read. `board`, `stop`, `system` and `err` mean the same in every
  line. With `serve`, `part` tells the clock's lines from the web app's.
- A problem that lasts, such as an agency that is down or a clock that is off, is logged
  for each board when it starts, changes and ends, not at every try or every refresh of an
  open page. Wrong passwords for the web app are logged, at most once a minute.
- In the web app, "Up to date" and "Out of date" are now "Connected" and "Not connected",
  since they tell about the page and not about the agencies' data.
- `serve` no longer loads an agency's schedule again when you add a board for a stop that
  you just found.

### Fixed

- A timetable that an agency publishes before it starts no longer replaces the one in force,
  which left boards without timetabled departures for days. It takes over on its first day.
- Adding a board while its agency's schedule loads for the first time no longer stops
  the loading, which left the agency's boards without a timetable for 15 minutes.
- When an agency's timetable has not started or has ended, the web app says on which date,
  instead of that the departures could not be loaded.
- In the web app, "Keep this stop" also appears when the stop's departures or your
  configuration could not be read at first.
- A trip that an agency's live feed gives to two vehicles shows once where both have
  the same time.
- In the web app, the letter beside a board's name points to its fallback while the
  times are from there. The API marks the sources in use with `used`.
- Asking for a stop that an agency does not have no longer reads its whole timetable, or
  leaves a file in the cache directory.
- In the web app, boards after the ninth are numbered x, xi, xii, not 10, 11, 12.

## [0.14.0] - 2027-01-01

### Breaking

- Five settings have clearer names, and the old ones are refused as unknown. Change them
  in `config.toml` before you upgrade:

  | Was | Is now |
  |---|---|
  | `headsigns` | `destinations` |
  | `min_lead` | `walk_time` |
  | `duration`, under `clock` | `show_for` |
  | `max_stale`, under `clock` | `keep_old_for` |
  | `lifetime`, under `clock` | `remove_after` |

  The flags `--headsigns` and `--min-lead` of `departures` are now `--destinations` and
  `--walk-time`, and adding a board through the API takes `destinations`.

### Added

- The web app says how departures and stops are obtained: under "Sources" at the foot
  of the page, beside the stop search, and in Settings, with the clock's estimated
  requests to Transitland against the plan's limit. The API has it as `sources` and `via`.

### Changed

- The settings have the same order and explanations in `config show`, the web app and the
  example file, which starts with the boards. In the web app, the clock's seldom-used
  settings are in two groups: how the board looks, and its timing.
- Saving a stop in the browser asks for the layout on the clock only while "Show on the
  clock" is checked.

### Fixed

- "Updated" in the web app names time zones such as Lisbon's "WET" in browsers set to
  American English, which showed "GMT".
- The credit for Metro de Lisboa gives the license that its open data page states,
  CC BY-SA 4.0.
- A source that is slow or down no longer holds back the other boards in the browser.
  They show after 2 seconds at most, and the slow board keeps its last times while new
  ones load.
- The credit for Boston's MBTA names MassDOT, as its license agreement asks.

## [0.13.0] - 2027-01-01

### Breaking

- The configuration format of v0.11 and earlier is no longer read, and `config tidy`
  no longer converts it.

### Added

- `serve` shows your boards in a web browser and finds agencies and stops, on a
  phone, a tablet or a computer. It also runs the clock when there is one, so it
  can replace `clock run`. Only this computer can open it unless you say
  otherwise. It can be a departure board on a
  [monitor or wall screen](docs/web.md#on-a-wall-screen). See [docs/web.md](docs/web.md).
- Add, change and remove boards in the browser, and change the clock's settings. A
  change reaches the clock in seconds. The clock's login, feed addresses and
  `[providers]` sections are edited only in the file. The [API](docs/api.md) does the same.
- Where a board is added or changed in the browser, its destinations can be picked like
  its lines, and a note says when the clock has no room for all of them.
- `agencies` finds the MTA subway by "NYC" and BART by "SF". A catalog entry can list such
  names in `aliases`.
- `compose.yaml` runs the web app and the clock on a NAS or home server, without
  editing anything first.
- `serve` follows changes to the configuration file, on the pages and on the
  clock, without a restart. A file with a mistake leaves the boards from before it.
- `show = false` in a board's `[boards.clock]` keeps it off the clock. The web app
  and `departures` still show it.
- The web app credits the agencies whose data it shows.
  [docs/data.md](docs/data.md) says what their terms ask of you.
- `Line.GroupKey` in the library: the same for the lines that riders see as
  one, to group departures by.
- When `agencies`, `stops` or the questions of `config add` and `config edit`
  find nothing, they suggest the search you probably meant, such as
  `did you mean "embarcadero"?`.
- A `[providers]` section can say whose data it reads, with `credit` and
  `license`. `config add` writes the license that a directory states, and
  `systems` shows the credit that a verified system asks for.

### Changed

- `departures` and the API always name the time zone beside the time, such as
  `11:49 EST`, not only when it differs from yours.
- `transit.Group` in the library puts route IDs with one name, mode and color
  in one row, so a row's `Line.ID` may not be that of all its departures.
- Suggestions for a mistyped command, option or board name count two swapped
  letters as one mistake.

### Removed

- `show_timezone`, `--show-timezone` and `TIMETABLE_SHOW_TIMEZONE`, now that the
  time zone always shows. A file with the setting still works, and `config tidy`
  removes it. The flag still passes, with a warning, until the next version.

### Fixed

- A line that its agency splits into several route IDs, such as Carris's 727,
  shows once. It took a row, or a cell of the clock's grid, for each. (#34)
- Trips on a detour no longer show a second time as line "unknown", as they
  did in Halifax, whose feed describes each such trip twice. A detour's temporary stops
  show the line's name too.
- Columns line up, in `clock preview` too, for names with wide characters, such as "東京", and with
  accents written as separate characters.

## [0.12.0] - 2026-12-25

### Breaking

- The configuration format is shorter. This version still reads the old one,
  with a warning; the next will not. `config tidy` converts a file, and
  v0.11 and earlier cannot read the result:
  - A board with one stop takes `system`, `stop` and its filters directly;
    `[[boards.stops]]` is for several.
  - `system` replaces `provider`, and names a verified system without a
    `[providers]` section. Its keys are read from the environment.
  - `timezone` and `quiet_hours` move into `[clock]`, and a board's
    `poll_interval`, `active_hours`, `max_stale` and `timezone` into its
    `clock`.

  With Docker, follow "Updating from v0.11 or earlier" in
  [docs/clock.md](docs/clock.md). Keep a copy of the old file: v0.11 cannot
  read the new one, and its error can print a password from it.
- `config add` writes the new format, and asks for `config tidy` first on a file
  in the old one.
- The commands that v0.11 renamed are no longer explained: `agencies search`,
  `stops search`, `systems show` and `config init`. "search" and "show" are now
  read as words to search for and as an ID.
- `systems ID` prints a board to paste for a verified system, which needs no
  `[providers]` section.

### Added

- `config tidy` puts the configuration in order and in the new format,
  without changing what it means or losing a comment. It shows the difference
  and asks before saving, and keeps the old file as `config.toml.bak`;
  `--stdout` prints the result instead.
- `config show` lists the boards and the settings for the whole file, and
  `config show BOARD` every setting the board can take, with its value or
  default and what it does. Passwords written in the file are hidden.
- `config edit [BOARD]` changes settings by question: it lists them as `show`
  does, checks each answer, searches for stops as `add` does, and saves once at
  the end, after showing the difference. The rest of the file stays as it is.
  It also renames a board.
- `departures` and `stops` use a system's schedule when its key is not set and
  the schedule needs none. A board whose system needs a key for everything no
  longer stops the others.
- `config remove BOARD` takes a board out, after showing what goes, and offers to
  remove a `[providers]` section that no other board uses. The rest of the file
  stays as it is.
- `config add` puts a new `[providers]` section after the others and before the
  boards, with where to get its key. A verified system needs no section.
- `config add --static URL --realtime URL` adds an agency that no search finds,
  and its questions offer the same. `--key-param` or `--key-header`, with
  `--key-var`, say how the feed takes a key. An address with a key
  that is recognized in it is refused, or at a terminal, changed to read an
  environment variable, and a note names any other parameters that are saved. A
  section already in the file is used again only when it reads every feed given.
- Without a system's key, `config add` searches and checks stops in its
  schedule, where that needs no key.
- `systems ID` leaves out `type = "gtfsrt"`, which a feed's addresses imply.
- `config validate` notes settings for the clock in a file without a clock
  address, and `[providers]` sections that no board uses.
- A `[providers]` section with `static_url` or `realtime_urls` needs no
  `type`, and one named after a verified system needs no `system`.
- `catalog.Identify` in the library: the system or provider type that a
  provider block reads.
- `show_timezone = true` in the configuration, `--show-timezone` or
  `TIMETABLE_SHOW_TIMEZONE=true` names the time zone beside the time in
  `departures` even when it is yours. Earlier versions refuse a file with
  this key, so remove it before going back to one.

### Changed

- `stops` lists the stops with the name you searched for first.
- A mistake in the configuration is explained with its line and what to write.

### Fixed

- A time without its unit, such as `window = 60`, is an error. It was read as
  60 nanoseconds, so the board showed nothing.
- An error about an unknown setting names it and its line, and no longer
  prints the lines around it, which could hold a password.
- When `config add` cannot write the file, as with a read-only mount, it says
  to use `--stdout`.
- An agency whose name starts with a digit, such as "511 Bay Area", gets a key
  variable that the configuration can read.

## [0.11.0] - 2026-12-25

### Added

- `stops` finds "Times Sq" from "times square" and "Warschauer Str." from
  "Warschauer Straße": the ways a word is shortened in stop names match each
  other, "oe" finds "ö", and "and" or "&" between two streets is ignored.
- `stops` with a station's ID, in any case, lists its platforms, which is how
  many systems tell directions apart; `config add` offers them too.
  Stations come before other stops, and one is found by its platforms' name
  too. `stops --json` marks them with `station`, and in the library,
  `transit.Stop` has a `Station` field.
- `long_waits = "minutes"` in the configuration, `--long-waits minutes` or
  `TIMETABLE_LONG_WAITS=minutes` keeps waits of an hour or more in minutes.
  Earlier versions refuse a file with this key, so remove it before going
  back to one.
- `transit.StopTimezoner` in the library: providers that know a stop's time
  zone.
- `departures --json` lists each board's upstream errors in `problems`,
  as RFC 9457 problem details (`title`, `status`, `detail`, `instance`)
  with a `hint` and `retryable`, and after a redirect the URL first asked
  in `requested`. `partial` is unchanged.
- `transit.Problem` and `transit.NewProblem` in the library: an HTTP
  error from an upstream server, with a hint, for providers to wrap.
- `clock run` logs the status, URL and hint of an upstream error as
  fields under `problems`.

### Changed

- **Breaking:** the search commands are shorter: `agencies lisbon`,
  `stops bart embr` and `systems bart` replace `agencies search`,
  `stops search` and `systems show`. The old spellings name the new ones.
- **Breaking:** `config add` creates the configuration file when there is
  none, and replaces `config init`. To start over, as `config init --force`
  did, delete the file first. In a new file, the commented `[clock]` block
  is at the top.
- `departures` shows the stop's own time, and names the zone when it differs
  from yours: `Harvard  11:49 EST`. Times in `--json` have the stop's UTC
  offset too. When the zone is unknown, or a board's stops are in several,
  the time is yours, with its zone.
- `departures` gives the time of departure for waits of an hour or more, such
  as `13:04` instead of `75`, or `Sat 08:05` for the first on another day,
  and says when the next departure is tomorrow.
- `config add --system --stop` checks the stop and refuses one the system
  does not know. If it cannot check, it warns and saves the board. Lines
  that do not leave from the stop get a note, and at a terminal are asked
  for again.
- Clearer errors: a missing key is named by its variable, with where to get
  one; `mta` suggests `mta-subway`; a stop ID in the wrong case suggests the
  right one; and when a `--directions` filter hides everything, the note
  says where each direction goes; for `--headsigns`, it lists the final stops.
- "No departures in the next" gives a window of two or more whole hours in
  hours.
- `config add` saves nothing if the file was changed while it was asking its
  questions, instead of overwriting the change.
- When a server refuses or fails a request, `departures` says which one
  and what to do, below the board and in its warnings, such as
  "gtfspublic.metrarr.com refused access (403 Forbidden). Check the key
  and headers the source needs." This shows too when a fallback stood in
  for the stop, so schedule-only times no longer look like a working
  feed. When a redirect led to another host, the sentence names both. An
  error that mixes a server's answer with another failure ends with a
  "To fix:" line. In the library, hints such as "check api_key" moved from
  the error text to `Problem.Hint`.
- With several boards, every warning and error names its board.
- `clock preview` shows, and with `--push` sends, the other boards when one
  board's sources all fail. It still ends with an error naming that board.

### Fixed

- An empty `--lines`, `--headsigns` or `--directions`, such as from an unset
  shell variable, is ignored instead of hiding every departure.
- Control characters in system IDs from a directory no longer reach the
  terminal.

## [0.10.0] - 2026-12-04

### Added

- Tab completion offers what searches found: the systems from `agencies
  search`, including Mobility Database and Transitland IDs, and the stop
  IDs from `stops search`, with their names. `departures SOURCE <TAB>`
  and `config add --system SOURCE --stop <TAB>` list the stops found in
  that source, the ones last used first. They are kept in `recent.json`
  in the cache directory, which `cache clear` deletes; with
  `--cache-dir off` nothing is kept. `departures SOURCE STOP…` adds the
  stops that answered. Stops found through a `[providers]` block that
  names a `system` are offered for that system's ID too. Stop IDs that contain `:`, spaces or control
  characters are not offered, because the shells' completion scripts
  split lines and words there.
- Chicago's CTA (`cta`): 'L' trains and buses, with a free GTFS-Realtime
  key in `CTA_API_KEY`.
- `gtfsrt` takes `api_key` and `api_key_param` for feeds that take their
  key in the URL: the key is added to every realtime URL as that query
  parameter, and stays out of error messages.

### Changed

- A realtime feed that answers with an error page instead of GTFS-RT,
  with a 200 status, now says so: the error names what came back (XML,
  JSON or HTML) and quotes the agency's message where there is one, such
  as "Invalid API key.", instead of a decoding error.

## [0.9.0] - 2026-12-01

### Added

- A fallback for each stop: `[boards.stops.fallback]` names a second
  source, such as the agency's schedule through `gtfsrt`, that stands in
  while the stop's own source has no data newer than `max_stale`, or none
  yet. Its times show as scheduled unless the fallback is live itself,
  and the first good fetch from the stop's own source switches back. The
  fallback's `lines`, `headsigns` and `directions` are its own;
  `min_lead` and `keep_canceled` come from the stop. `departures <board>`
  falls back too and says so under the board.
- `config add` adds another board to the configuration file, asking as
  `config init` does, or from `--system` and `--stop`. It appends to the
  file, so comments are kept, and adds a `[providers]` block only when the
  file has none for the system. When the file sets a `[clock]`, it also
  asks for the board's layout; `--layout` on `config add` and
  `config init` sets it.
- The README answers common questions, and `docs/clock.md` has a
  troubleshooting section.
- A board with nothing in its window shows when the next departure
  leaves, within a day: "Next 5:42" on the clock, and
  `No departures in the next 90 minutes; next at 05:42` from
  `departures`, whose `--json` adds `next`. `next_text` in
  `[boards.clock]` translates "Next". Sources with predictions only, such
  as `tfl`, keep `empty_text`. On `transitland` this costs a request per
  stop when the whole board empties, such as once a night, and another
  every 15 minutes while it finds nothing or only a trip the board's own
  fetch no longer lists, such as a canceled one; `departures` costs one
  per stop on each run that finds nothing in its window.

### Changed

- `config init --stop` without `--system` now asks for `--system` instead
  of starting the questions and ignoring `--stop`.
- At a terminal, `config init --name` and `--lines` answer their
  questions instead of being ignored, and a bad `--name` or `--layout` is
  refused before the first question.

## [0.8.0] - 2026-11-27

### Added

- London: the `tfl` system and provider read live predictions from
  Transport for London's Unified API for the Tube, DLR, London Overground,
  Elizabeth line, Tram, buses and river buses. It works without a key at
  a lower rate limit; with `TFL_APP_KEY` set, `departures tfl …` uses it.
  `stops search tfl <words>` lists each bus stop with its letter and
  direction, since only single stops have arrivals, and finds a bus stop
  by the code on its sign.
- Busy stops: a board's `[boards.clock] group` setting can give each
  line and direction one row (`"direction"`), named after the next trip,
  or each trip its own row, soonest first (`"train"`, rows layout only).
  A stop's `directions`, and `departures --directions`, keep only the
  departures in those directions. `tfl` names Tube directions after the
  platform, such as `Westbound`, and `gtfsrt` uses the trip's
  `direction_id`. `departures --json` shows each departure's
  `direction`. Before this, a branching line such as the Piccadilly at
  Russell Square showed its two soonest destinations, often both in one
  direction.
- `gtfsrt` reads the dates a schedule covers, from its calendar, or
  `feed_info.txt` without one. Outside them, departures come with a
  warning that the schedule has ended or not yet started, and a board
  with only the schedule to go by and nothing planned shows an error
  instead of "No departures". The schedule is checked with the server
  when its last day ends, and hourly while it is out of date once the
  server has answered a conditional request, rather than once a day.
- Catalog systems can have `optional_options`: settings, such as a key
  that raises a rate limit, read from the environment when set. `systems`
  lists them, and `systems show` and `config init` write them commented
  out.

### Changed

- Cached GTFS schedules that have ended and that no run has used for a
  week are deleted, with the stop times read from them. Before this, they
  stayed until `cache clear`.

### Fixed

- After the server answered that a cached schedule had not changed, a
  failure to update the file's time marked a valid schedule as partial.
- A long-running `clock run` that started from a cached schedule counted
  its daily check from when it started, so up to two days could pass
  between checks. It now counts from the schedule's last check.

## [0.7.0] - 2026-11-26

Upgrading: catalog systems have new IDs, such as `mta-subway` for
`nyc-subway`, and Metro de Lisboa's environment variables are now
`METRO_LISBOA_*`; see Changed.

### Added

- `agencies search <words>` finds agencies by name or place, each with the
  system that carries it: the verified systems, every feed in the Mobility
  Database's public list, and, with `TRANSITLAND_API_KEY` set,
  Transitland's operators. An agency whose name or acronym is the search
  exactly comes before ones that only contain it. A regional or national
  feed that carries many agencies is marked as shared, and `systems show`
  names it after the feed rather than one of its agencies. A Transitland
  result whose agency publishes predictions reads `realtime?`, since
  Transitland does not always pass them on; `systems show` says whether
  a system is read through Transitland. Every ID the Mobility Database
  uses works, including `ntd-`, `tdg-`, `jbda-` and `odpt-` ones, while a
  mistyped verified ID such as `bart-2` still gets a "did you mean" at
  once. A result's ID, such as `mdb-2929` or `f-eyc-cp`, works in
  `departures`, `stops search` and `systems show` without a configuration
  file. `systems show` prints
  its `[providers]` block, with `${NAME}` for any key the feeds need and
  where to get one, and warns about schedules too large for a small
  machine. Where Transitland lists the feed URLs and they need no key, the
  block uses `gtfsrt`, which spends no Transitland quota on departures;
  working that out takes two or more Transitland requests, kept a week in
  the cache directory. `cache clear` also removes the saved feed list and
  these lookups.
- `config init` writes a starting configuration. At a terminal it asks for
  an agency or city and searches for systems as `agencies search` does,
  then searches for your stop, offers to keep some of its lines, and saves
  a board; `--system` and `--stop` do the same without questions. A
  system found in the Mobility Database or Transitland is written out in
  full, named after the agency you picked (or its ID, for a name without
  Latin letters, or its place, for a list of agencies) and `${NAME}` for
  any key, so the file does not depend on the search. A schedule too large for a small machine is
  warned about before it is downloaded.
- `gtfsrt` shows timetabled trips from the schedule, with the realtime
  prediction where a feed has one, so a stop no longer reads "No
  departures" while a scheduled bus is 20 minutes away, and a realtime
  outage no longer blanks a board. Delays sent without a time, and delays
  carried forward from an earlier stop, now apply. Feeds that name trips
  by route and start time instead of trip ID, such as HSL's, are matched
  too. `realtime_urls` is optional, so an agency that publishes only a
  schedule works, and `departures --static URL STOP` needs no
  `--realtime`. Trips without a headsign are named after their last
  stop. Where realtime trips do not match the schedule's, lines with
  realtime trips show only those and a warning is logged;
  `timetable = false` turns timetabled trips off, as `mta-subway` does.
  Without `realtime_urls`, a schedule that gives no timetable is an error
  rather than an empty board.
  The first query for a stop reads the schedule's `stop_times.txt` (about
  5 seconds for HSL), and the result is saved in the cache directory.
- `departures` with no arguments shows every board in the configuration,
  and `departures NAME` one board, with the board's filters, `window` and
  `per_row`; flags given on the command line replace them. Boards no longer
  need a `[clock]`, so the configuration can serve the terminal alone.
  Boards and stops are fetched at the same time.
- Release binaries for Linux, macOS and Windows (amd64 and arm64), with
  checksums and build provenance, on each GitHub release. Install with
  `mise use -g github:mjrossi/urbanist-timetable` or from the release page.
- `cache clear` deletes the cached GTFS schedules, which otherwise stay in
  the cache directory even after no board uses them. Library users can call
  `providers.ClearScheduleCache` or `gtfsrt.ClearCache`.
- GTFS schedule downloads are logged to stderr, with their size and time, so
  a first run that downloads several schedules no longer sits silent.
  `--log-level debug` also logs each stop `departures` fetches and how long it
  took. A bad `--log-level` or `--log-format` is rejected before any command
  runs. Library users can pass `providers.WithLogger` or `gtfsrt.WithLogger`.
- Errors from the command line come with a hint for what to do next. A
  mistyped command, flag, system or source gets a "did you mean". A stop
  name given where an ID belongs gets the `stops search` command that
  finds its ID. A provider that needs settings gets a pointer to where they
  go.
- Shell completion for bash, zsh and fish (`completion`), covering
  commands, flags, systems, provider blocks and board names.
- `config example` prints the annotated example configuration.
- `stops search --json`.
- `stops search` and `config init` name the lines at each stop, and
  where they go from it, when several stops share a name, such as one
  per direction or platform: `Times Sq-42 St 7X to 34 St-Hudson Yards or
  Flushing-Main St`, numbered lines in numeric order, and a line name an
  agency repeats at the start of its headsigns left out. `gtfsrt` reads
  them from the timetable, and with `timetable = false` from a cached
  schedule only; `transitland` spends a departures request per stop, for
  at most 10 stops, looking a day ahead. Library users can call
  `transit.StopLiner` and sort lines with `transit.CompareLines`.
- `--help` gives examples for each command, and the root help a
  getting-started sequence.
- `systems` names the environment variables a system needs, and marks
  those already set.
- `transitland` boards are titled with the stop's name from its
  departures, without a request of their own, instead of its ID.
- A feed whose server cannot be reached (an unknown host, a refused
  connection or a timeout) gets a hint to try again later or another
  search result.
- `departures` says how many departures `--lines`, `--headsigns` or
  `--min-lead` hid when they hid all of them, and which lines the stop has.

- The README explains how to use the packages from Go, and
  `examples/departures` is a complete program that does. Runnable examples
  document the main packages.
- For programs that import `pkg/`: `transit.Filter.Narrows` reports
  whether a filter asks for less than every departure.

### Changed

- Catalog systems are renamed after their agency: `mta-subway` (was
  `nyc-subway`), `mbta` (`boston-mbta`), `hsl` (`helsinki-hsl`), `bart`
  (`sf-bart`), `metro-lisboa` (`lisbon-metro`) and `carris-metropolitana`
  (`lisbon-carris-metropolitana`). Configurations that name a system with
  `system =` need the new ID; an old ID's error names the new one. The
  environment variables for Metro de Lisboa's keys are now
  `METRO_LISBOA_CLIENT_ID` and `METRO_LISBOA_CLIENT_SECRET`. `systems`
  lists them as the verified systems, with each one's agency, and points
  to `agencies search` for the rest.
- Completion and "did you mean" offer systems and provider blocks, no
  longer provider types such as `gtfsrt`, which need settings to work.
- A board's stops are fetched at the same time on each poll, rather than
  one after another.
- Several errors at once, such as from `config validate` or from several
  failing stops, are printed one per line instead of run together.
- A bad flag or argument prints a short error and points to `--help`,
  instead of printing the whole help.
- A file named with `--config` must exist. `TIMETABLE_CONFIG` may still
  name one that does not, as the Docker image does by default, for
  commands that work without a configuration.
- `stops search` aligns its IDs to the longest one, and at a terminal
  prints the `departures` command to use next.
- Stop search also ignores the accents in å, ø, ý and ÿ, and apostrophes,
  so "kings cross" finds "King's Cross". In `transitland`, a search of
  several words that Transitland misses as a phrase, such as "clark lake"
  for "Clark/Lake", is retried with its longest words, at most two more
  requests.
- Configuration: `[[boards]]` without `[clock]`, or `[clock]` without
  boards, is valid; `clock run` and `clock preview` still require both.
- `departures --json` for configured boards prints an array of boards,
  each with a `board` name.
- `--log-format` is `text` by default when stderr is a terminal, and
  `json` otherwise.

- For programs that import `pkg/`: the module needs Go 1.26, down from
  1.27.3.
- For programs that import `pkg/`: `Registry`, `Options`, `Factory`,
  `RegisterConfig` and `ErrUnknownProvider` move from `transit` to the new
  `registry` package; `NewRegistry` is `registry.New`, and `Registry.New`
  is `Registry.Build`. The core `transit` package has no configuration code
  and no dependencies outside the standard library.

## [0.6.0] - 2026-11-25

### Added

- `departures`: the next departures at one or more stops, in the terminal.
  The source is a provider block, a catalog system or a provider type, or
  feed URLs with `--realtime` and `--static`. Filters match the board
  settings (`--lines`, `--headsigns`, `--min-lead`, `--canceled`); `--json`
  prints JSON whose shape may change before 1.0, and `--watch` redraws.
- `--cache-dir` (`TIMETABLE_CACHE`) keeps GTFS schedules between runs,
  revalidating them after a day. It defaults to the user's cache directory;
  the Docker image uses `/data/cache`, so a restart no longer downloads
  the schedule again. `off` turns it off.
- An unknown stop or system suggests the command that finds the right one.

### Changed

- `run` and `preview` are now `clock run` and `clock preview`, beside the
  terminal commands. The Docker image runs `clock run` by default; a
  deployment that passes `run` itself must pass `clock run` instead.
- A `gtfsrt` board on a stop that is in neither the schedule nor any feed
  now fails, and backs off, instead of showing "No departures". A typo in a
  stop ID used to look like a quiet stop.
- For programs that import `pkg/`: `transit.StopNamer` gives a stop's name
  where a provider already holds it (`gtfsrt`, `metrolisboa`).
- The configuration file defaults to
  `~/.config/urbanist-timetable/config.toml` (or under `$XDG_CONFIG_HOME`)
  instead of `config.toml` in the working directory. Pass
  `--config config.toml` for the old behavior. The Docker image is
  unaffected: it sets `TIMETABLE_CONFIG`.
- `[clock]` and `[[boards]]` are optional together, so a file can hold only
  provider blocks for `stops search`. `run` and `preview` still need both.
- `stops search` reads only the named provider block, so an unset variable
  or an invalid setting elsewhere in the file no longer stops it. A
  misspelled key anywhere is still an error. A catalog system
  that needs keys reads them from `<SYSTEM>_<OPTION>` environment variables,
  such as `LISBON_METRO_CLIENT_ID`, when the file has no block for it.
- `config validate` reports providers as well as boards.
- For programs that import `pkg/`: `catalog.Resolve` and `catalog.Options`
  replace the internal provider resolution, and `providers.Open` builds a
  provider from a system or type name. Unknown systems and missing keys are
  typed errors (`catalog.ErrUnknownSystem`, `catalog.MissingOptionsError`).
- `gtfsrt.New` and `gtfsrt.Register` take options; `gtfsrt.WithCacheDir`
  keeps schedules on disk between processes.

## [0.5.0] - 2026-11-25

### Added

- `grid` layout: up to four lines of a busy stop on one board, each with its
  next departure and no destination.
- The README covers Transitland in more detail: plans and quotas, agencies
  known to work, live and scheduled times, and an example.
- `transitland` provider: thousands of agencies through the Transitland
  API, with timetabled trips shown alongside realtime ones. Needs a free
  API key. Each stop is fetched once per `refresh_interval` (5 minutes by
  default) to stay within the plan's monthly quota.
- `config validate` prints the estimated requests a month for each
  Transitland key, adding up blocks that share one, and warns when they
  exceed the smallest `monthly_quota` those blocks set; `run` logs the same
  at startup.

### Changed

- For programs that import `pkg/transit`: `transit.Metered`,
  `transit.Quota`, `transit.ModeForRouteType` and `Query.Contains` are new.
  `Query.Limit` and `Stop.Modes`, which the service never used, are removed,
  and `SortAndLimit` is now `SortByTime`. Providers return
  `transit.ErrUnknownStop` instead of an error of their own.

### Fixed

- `gtfsrt` no longer sends its `headers`, or the address it was redirected
  from, when a feed redirects to another host. Either could hold an API key.
- `metrolisboa` no longer sends its credentials when redirected to a
  subdomain or from https to http.
- `gtfsrt` and `metrolisboa` boards with `poll_interval = "15s"` read fresh
  data on every poll, instead of often repeating the previous poll's.
- A trip without a destination no longer takes the place of a named one on
  the `departure` layout.
- Errors about a `base_url` or `token_url` that is not http(s) no longer
  print it, since it can hold credentials.
- `stops search` lists `metrolisboa` stations of the same name in a stable
  order.
- The notes for `sf-bart` name the labels table correctly,
  `[boards.clock.labels]`.

## [0.4.0] - 2026-11-25

### Changed

- Errors in a config value name its key, and errors in `active_hours` also
  name the board.

### Fixed

- Hiding a board outside its active hours can no longer delete a script of
  the same name from the clock.
- Boards removed from the config now also leave the clock's app list,
  instead of staying there as "no data". This needs a state file that
  survives restarts (`--state` or `TIMETABLE_STATE`); the Docker image keeps
  it in `/data`, so mount a volume there. Boards removed before this version
  have to be deleted once in the clock's web UI.
- Names with accents, such as "São Sebastião", use the `matrix-light6` font,
  because the `small` font runs accents into their letters. Set
  `name_font = "small"` to keep the old look.
- A board that cannot be hidden because the clock is unreachable is no longer
  retried on every poll after its app has expired.
- Stopping the service no longer logs a publish warning.
- A board is no longer shown after its `active_hours` end because a fetch was
  still running, and is hidden even if its last push reported an error.

### Added

- `quiet_hours`, a night mode: every board is hidden during a daily window,
  and the service makes no requests except to hide them.
- `run --state` (`TIMETABLE_STATE`), the file that remembers the configured
  boards.
- The README explains what happens outside `active_hours`.
- `name_font` in `[boards.clock]` sets the font of destination names.
- Logs say which boards and stops are configured at startup, and when a
  board is first shown, loses all usable data, recovers, or is hidden and why.
  `--log-level debug` also logs every fetch and push.
- The README states the minimum firmware, AWTRIX NG 1.2.2: earlier releases
  have no layouts.

### Removed

- `awtrix.Client.DeleteApp`, which also erased a script of the same name. Use
  `ExpireApp`.

## [0.3.0] - 2026-11-24

### Changed

- **Breaking:** a board's clock settings (`layout`, `max_rows`,
  `overflow`, `lifetime`, `duration`, `font`, `empty_text`) move to a
  `[boards.clock]` table, and `[boards.labels]` becomes
  `[boards.clock.labels]`. Configs that still use the old keys fail to load,
  and the error names each key. To migrate, move the keys under a new
  table:

  ```toml
  [[boards]]
  name = "metro"
  poll_interval = "45s"

  [boards.clock]
  layout = "rows"

  [boards.clock.labels]
  "Santa Apolónia" = "Sta Apolónia"
  ```
- Boards that use the same provider share one download for each resource,
  so polling several boards together no longer sends duplicate API
  requests.
- Metro de Lisboa no longer retries a failed station download on every
  poll.

### Added

- An optional `timezone` for each board, used for its `active_hours`.
  Boards with no `timezone` use the top-level `timezone`, then `TZ`.
- `preview` marks names that will scroll in the `rows` layout, not only in
  `departure`.
- `docs/ARCHITECTURE.md`, `docs/rendering.md` and `SECURITY.md`.

### Removed

- Unused render color options.

## [0.2.0] - 2026-11-23

### Changed

- **Breaking:** renamed from `awtrix-ng-transit-tracker` to Urbanist
  Timetable. The image is now `ghcr.io/mjrossi/urbanist-timetable`, the
  binary `urbanist-timetable`, and the environment variables
  `TIMETABLE_CONFIG`, `TIMETABLE_LOG_FORMAT` and `TIMETABLE_LOG_LEVEL`
  (formerly `TRANSIT_*`). `config.toml` is unchanged.
- Design pass on the TC002 layouts.

## [0.1.1] - 2026-11-23

### Fixed

- The `rows` layout no longer cuts off the first departure time. The
  times box was 1–2 px too narrow.

## [0.1.0] - 2026-11-23

First release: live departures on an AWTRIX NG clock (Ulanzi TC002).

### Added

- Generic GTFS-Realtime provider, plus providers for Metro de Lisboa and
  Carris Metropolitana.
- Ready-made systems: Boston MBTA, Helsinki HSL, Lisbon Carris
  Metropolitana, Lisbon Metro, NYC Subway and SF BART.
- Commands: `run`, `preview`, `config validate`, `systems`, `stops search`.

[Unreleased]: https://github.com/mjrossi/urbanist-timetable/compare/v0.15.0...HEAD
[0.15.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.13.0...v0.14.0
[0.13.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/mjrossi/urbanist-timetable/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/mjrossi/urbanist-timetable/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/mjrossi/urbanist-timetable/releases/tag/v0.1.0
