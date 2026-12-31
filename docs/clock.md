# The clock

Urbanist Timetable shows departures on an
[AWTRIX NG](https://github.com/Blueforcer/awtrix-ng) clock: a Ulanzi TC002,
52 × 16 pixels. Each board in the configuration becomes one app on the
clock, and the clock rotates through its apps.

- [Setup](#setup)
- [Layouts](#layouts)
- [When boards are shown](#when-boards-are-shown)
- [How it behaves](#how-it-behaves)
- [The data volume](#the-data-volume)
- [Troubleshooting](#troubleshooting)

## Setup

The steps below run the clock alone, from a file that you write. To set it up in a
browser instead, start [the web app](./web.md#on-a-nas-or-home-server), give the
clock's address under "Settings", and add boards with "Find a stop".

You need a TC002 with AWTRIX NG 1.2.2 or later on your network, and Docker
on a machine that stays on, such as a NAS. Images for `linux/amd64` and
`linux/arm64` are published to `ghcr.io/mjrossi/urbanist-timetable`:

| Tag | Contents |
|---|---|
| `latest`, `0.12`, `0.12.0` | Releases |
| `main` | The latest commit on `main`, for fixes not yet released |

Before 1.0, a minor version may change the configuration, so pin a minor
tag such as `0.12` in place of `latest` in the commands below, and read
the [changelog](../CHANGELOG.md) before changing it.

### 1. Create the config

```bash
docker run --rm ghcr.io/mjrossi/urbanist-timetable:latest config example > config.toml
```

(or `cp config.example.toml config.toml` in a clone of the repository).

Set `clock.url` to your clock's address. The IP address is the safest
choice, because `awtrixng-xxxxxx.local` names often do not resolve inside
containers. As it ships, the example drives two boards from the `demo`
provider, so you can see the display working before choosing a real data
source.

The remaining commands run the CLI in the container. A shell alias keeps
them short:

```bash
alias urbanist-timetable='docker run --rm -v "$PWD/config.toml:/config/config.toml:ro" ghcr.io/mjrossi/urbanist-timetable:latest'
```

Create `config.toml` before using the alias. If the file is missing,
Docker creates an empty directory with that name in its place.

### 2. Pick a data source

Search for your system by agency or city:

```bash
urbanist-timetable agencies lisbon
urbanist-timetable systems mdb-2929      # what it is, and what to paste into config.toml
```

The search covers the verified systems (`urbanist-timetable systems`),
the [Mobility Database](https://mobilitydatabase.org/)'s list of feeds,
and, with `TRANSITLAND_API_KEY` set,
[Transitland](https://www.transit.land/)'s operators. The agency shown is
whoever published the data, so if a name finds nothing, try the city;
countrywide feeds, such as national railways, are found by the country's
name. `systems ID` says when a feed needs a key; see
[providers.md](./providers.md) for each provider's settings.

### 3. Find your stop

```bash
urbanist-timetable stops mta-subway times sq
urbanist-timetable stops mta-subway 127      # its platforms, one per direction
```

The first argument is a system ID or a `[providers.NAME]` section in
`config.toml`. Where several stops share a name, such as one per
direction or platform, each is listed with the lines that leave from it
and where they go, such as `7X to 34 St-Hudson Yards or Flushing-Main St`.

### 4. Add a board

```toml
[[boards]]
name = "uptown"
system = "mta-subway"
stop = "127N"        # Times Sq-42 St, northbound
lines = ["1"]

[boards.clock.labels] # names that fit the display
"Van Cortlandt Park-242 St" = "Van Cortlandt"
```

Pick a [layout](#layouts) for the board, and delete the demo boards and
providers you do not use. [`config.example.toml`](../config.example.toml)
documents every setting. With the binary installed,
`urbanist-timetable --config config.toml config add` adds the board
for you, with a `[providers]` section if it needs one, and asks for the board's layout. The alias mounts the file
read-only, so through Docker print the new file with `--stdout` and replace
it yourself:

```bash
urbanist-timetable config add --system bart --stop MONT --layout grid --stdout > config.new && cat config.new > config.toml && rm config.new
```

`config remove BOARD --stdout` works the same way. `config edit` asks questions,
which would end up in that output, so use the installed binary for it. A running
container reads the changed file when it is restarted, or by itself if it runs
[`serve`](./web.md#changing-the-file-yourself).

### 5. Check it

```bash
urbanist-timetable config validate       # checks the file and builds its providers and clock client
urbanist-timetable clock preview         # fetches once and prints what each board would show
urbanist-timetable clock preview --push  # ...and pushes it to the clock once
```

`clock preview` marks names too wide for their space on the display; give
them shorter names under `[boards.clock.labels]`.

### 6. Run it

```bash
docker run -d --name urbanist-timetable --restart unless-stopped \
  -v "$PWD/config.toml:/config/config.toml:ro" \
  -v timetable-data:/data \
  ghcr.io/mjrossi/urbanist-timetable:latest
docker logs -f urbanist-timetable
```

Or with Docker Compose:

```yaml
services:
  urbanist-timetable:
    image: ghcr.io/mjrossi/urbanist-timetable:latest
    restart: unless-stopped
    volumes:
      - ./config.toml:/config/config.toml:ro
      - timetable-data:/data
    # environment:
    #   AWTRIX_PASSWORD: ...   # referenced as ${AWTRIX_PASSWORD} in config.toml

volumes:
  timetable-data:
```

Mount a volume at `/data`, as above; [the data volume](#the-data-volume)
says why. `clock run` reads the configuration at startup, so restart the container
after editing it. To update, run `docker compose pull && docker compose up -d`.
The container only makes outgoing requests, to transit APIs and to the
clock, so it needs no published ports. To build the image yourself, clone
the repository and run `docker build -t urbanist-timetable .`.

`${NAME}` in the `[clock]` and `[providers.*]` settings is read from the
environment, so keys and passwords can stay out of `config.toml`. Pass
them with `-e NAME=...` or Compose's `environment:`. A variable that is
referenced but not set is a configuration error for the clock; `departures`
shows the boards that do not need it, and the schedule where that needs no key.

### Adding the web app

`serve` does what `clock run` does, and shows [the web app](./web.md) too. Your
`config.toml` works as it is; one from v0.11 or earlier needs
[converting](#updating-from-v011-or-earlier) before it can be changed in the browser.

1. Stop the old container, or both push to the clock: `docker compose down`, or
   `docker rm -f urbanist-timetable`. The boards leave the clock within a few minutes,
   unless the new container is running by then.
2. In a new folder, get `compose.yaml` and start it, as in
   [web.md](./web.md#on-a-nas-or-home-server). Copy your variables, such as
   `AWTRIX_PASSWORD`, to its `environment:` first.
3. [Put your file in it](./web.md#bring-a-file-or-keep-a-copy). It is used within 10
   seconds.

The old data volume is not needed: schedules are downloaded again. To go back, stop
this container and start the old one, whose file has not changed.

### Updating from v0.11 or earlier

The configuration format changed after v0.11. This version still reads the
old one, with a warning in the logs; the next will not.

1. Keep a copy of the file, which v0.11 needs if you go back:

   ```bash
   cp -p config.toml config.toml.v0.11
   ```

2. Replace the container with one from the new image. If you pinned a version,
   change it first, in the alias from [step 1](#1-create-the-config) too. With
   Compose:

   ```bash
   docker compose pull && docker compose up -d
   ```

   With `docker run`, restarting is not enough, because a container keeps its
   image:

   ```bash
   docker pull ghcr.io/mjrossi/urbanist-timetable:latest
   docker rm -f urbanist-timetable    # then `docker run` again, as in step 6
   ```

3. Convert the file, with the alias. `urbanist-timetable --version` must say
   0.12 or later. `cat` keeps the file's owner and permissions:

   ```bash
   (umask 077; urbanist-timetable config tidy --stdout > config.new) && cat config.new > config.toml && rm config.new
   ```

4. Restart the container, with `docker compose restart` or
   `docker restart urbanist-timetable`.

To go back, put `config.toml.v0.11` in place of `config.toml` before you change
the image. v0.11 cannot read the new format, and its error prints the lines
around each setting it does not know, which can include a password.

`config tidy` does not convert boards that are written as one inline list: write
them as `[[boards]]` first.

## Layouts

A board's `layout`, in its `[boards.clock]` section, decides what fits on
the 52 × 16 display:

| Layout | Shows | Suits |
|---|---|---|
| `departure` (default) | One line and direction, its destination across the full width, and the next few times | A metro or rail platform; one board per direction |
| `rows` | Two lines or directions, one per row, each with its destination and times | A stop where seeing two routes at once matters |
| `grid` | Up to four lines, each with its next time, no destination | A busy bus stop where every bus goes the same way |

### departure

Like a platform sign: the destination on top, then the line's color (or
bus number) and minutes until the next departures.

```
Sta Apolónia
────────────
▌ 3 · 8 · 14
```

About 13 characters of destination fit, so most names need no label. The
board shows the first line and direction, in name order, that has
departures, so pin it to one with the stop's `lines` and `headsigns` (or
`directions`), and add a board per direction you want:

```toml
[[boards]]
name = "baixa-azul"
system = "metro-lisboa"
stop = "BC"
lines = ["Azul"]
headsigns = ["Santa Apolónia"]
```

A departure under a minute away shows as `Due`.

### rows

```
▌Sta Apolónia      4
▌Telheiras     1 · 6
```

The soonest two lines and directions are shown, in a fixed order so rows
do not swap places between pushes. A second time is shown only if the
destination still fits beside it. `max_rows = 1` shows a single row.

```toml
[boards.clock]
layout = "rows"
```

### grid

```
732   5   736   7
744  12   783   8
```

Each cell is one line and its next departure, with no destination, so all
of a line's destinations share a cell. Use it where every vehicle goes the
same way, or pin the direction with the stop's `headsigns`. It also suits
agencies that publish no destinations, such as Carris in Lisbon.

```toml
[boards.clock]
layout = "grid"
```

### Busy stops

A stop with many destinations, such as a branching Tube line, fills a
`rows` board with the two soonest destinations, often both in one
direction. Two settings help. At Russell Square, on the Piccadilly line,
this shows one row each way, named after the next train:

```toml
[[boards]]
name = "russell-sq"
system = "tfl"
stop = "940GZZLURSQ"
clock = { layout = "rows", group = "direction" }
```

Or keep one platform with the stop's `directions` and list its next
trains, like the sign on the platform:

```toml
[[boards]]
name = "russell-sq"
system = "tfl"
stop = "940GZZLURSQ"
directions = ["Westbound"]
clock = { layout = "rows", group = "train" }
```

What a provider calls each direction is in
[providers.md](./providers.md).

### Reading the display

- Live predictions are bright, with a one-pixel amber dot at their top
  right. Times from the schedule are dimmed, without the dot. While a
  source is failing, its last good times are shown dimmed too.
- Only as many times as fit are shown, set by the board's `per_row`
  (default 3); times never scroll.
- With the stop's `keep_canceled = true`, a canceled trip is struck
  through, and never pushes the next trip you can catch out of its row.
- With no departures in the board's `window`, the board shows when the
  next one leaves within a day, such as "Next 5:42", or its `empty_text`
  ("No departures") if none is known. Sources with predictions only, such
  as `tfl` and `metrolisboa`, know nothing past them, so their boards
  show `empty_text`.

### Names that do not fit

`clock preview` marks them. Give a destination a shorter name under
`[boards.clock.labels]`:

```toml
[boards.clock.labels]
"Santa Apolónia" = "Sta Apolónia"
```

Otherwise a name scrolls in its space, or with `overflow = "clip"` is cut
off. Names with accents above letters ("São Sebastião") are drawn in the
`matrix-light6` font, which keeps the accents legible; `name_font`
chooses another.

### Other settings

All optional, in `[boards.clock]`, or for a few, on one line of the board:
`clock = { layout = "rows", max_rows = 1 }`.

| Setting | Default | Meaning |
|---|---|---|
| `show` | `true` | `false` keeps the board off the clock; `departures` and the web app still show it |
| `layout` | `departure` | `departure`, `rows` or `grid` |
| `max_rows` | `2` | Rows in the `rows` layout: 1 or 2 |
| `group` | `destination` | What a row stands for: `destination`, `direction`, or `train` (`rows` only); see [Busy stops](#busy-stops) |
| `overflow` | `scroll` | `scroll` or `clip` for names too wide for their space |
| `poll_interval` | `60s` | How often to fetch and push; at least `15s` |
| `active_hours` | all day | When the board is shown; see [When boards are shown](#when-boards-are-shown) |
| `timezone` | the `[clock]` one | Time zone for `active_hours` and "Next 5:42" |
| `max_stale` | `10m` | How long the last good data is reused while a provider fails |
| `lifetime` | 3 × `poll_interval` | How long the clock keeps the app without a fresh push |
| `duration` | the clock's setting | Time on screen per rotation, such as `"10s"` |
| `font` | `small` | Font for the whole board |
| `name_font` | chosen per name | Font for destinations, `empty_text` and `next_text` |
| `empty_text` | `No departures` | Shown when nothing departs in the window or within a day |
| `next_text` | `Next` | Comes before the next departure's time when nothing departs in the window, such as `"Próxima"` |
| `labels` | none | Shorter display names for destinations |

The design rules behind the layouts are in [rendering.md](./rendering.md).

## When boards are shown

Two settings take a daily window such as `"06:30-23:30"`, which may run past
midnight:

- A board's `active_hours`, in its `[boards.clock]`, are the hours you want to see it, such as your
  commute. They are not the agency's service hours.
- `quiet_hours`, in `[clock]`, are a night mode for the whole service. They
  hide every board, whatever its `active_hours`, and always follow the
  `timezone` in `[clock]`.

Without `timezone`, the `TZ` environment variable applies, which in the
image is UTC unless you set it. A board's own `timezone` overrides
that one, for boards from another city; `"Local"` there means the `TZ`
zone. The same zone is used for the time in "Next 5:42".

A hidden board is not polled, and the clock skips it. When quiet hours
begin, each board is hidden within one `poll_interval`, retried if the clock
does not answer, until the app's `lifetime` has passed. After that the
service uses no network at all until they end. If it is started during quiet
hours, it sends nothing, so boards still on the clock from an earlier run
leave when their `lifetime` ends. `clock preview` and `stops` still work. The
display stays on and shows the clock's other apps.

A hidden board returns to the same place if you have arranged the rotation in
the clock's web UI, which lists it as "no data" meanwhile. Boards you have
not arranged return at the end of the rotation.

Stopping the service works the same way: its boards leave the display when
their `lifetime` ends, and the web UI lists them as "no data" until it runs
again.

## A fallback for each stop

A stop can name a second source to show while its own is down, such as
the agency's schedule for a stop whose live times come from its own API:

```toml
# Metro de Lisboa's GTFS schedule, as `systems tld-716` prints it
[providers.metro-schedule]
static_url = "https://www.metrolisboa.pt/google_transit/googleTransit.zip"

[[boards]]
name = "baixa"
system = "metro-lisboa"
stop = "BC"
lines = ["Azul"]
fallback = { system = "metro-schedule", stop = "BC", lines = ["Az"] }
```

The fallback is fetched only while the stop's own source has no good data
newer than `max_stale`, or none yet, as at a start during an outage; until
then the last good data is shown, dimmed.
Its times show as scheduled, dimmer and without the live dot, unless the
fallback has live data itself. The first good fetch from the stop's own
source switches back. The logs say when a stop switches either way. An
answer with no departures counts as data, so a suspended line or the end
of service is not replaced by the fallback's timetable.

Sources name lines and directions differently, so the fallback's
`lines`, `headsigns` and `directions` are its own: set them with
`stops` and `departures` against the fallback. `min_lead` and
`keep_canceled` come from the stop. `departures <board>` falls back too
and says so under the board; its `--lines`, `--headsigns` and
`--directions` replace the fallback's filters as well as the stop's.

## How it behaves

- Each push sets a lifetime (three poll intervals by default), so the app
  disappears from the clock if the service stops instead of showing stale
  times.
- If a provider fails, the last good data is reused for up to `max_stale`
  (10 minutes by default) while the provider is retried with backoff.
  Minutes are recomputed on every push. After that, a stop with a
  [fallback](#a-fallback-for-each-stop) shows the fallback.
- A board removed from the configuration is removed from the clock at the
  next start, including its place in the rotation. If the clock is off, this
  is retried with backoff, from one minute up to one hour. Apps of other
  senders, scripts and built-in apps are left alone.
- Logs show each board's configuration and changes of state. Set
  `TIMETABLE_LOG_LEVEL=debug` to log every fetch and push.
- The clock forgets pushed apps when it restarts; the next poll restores
  them.

## The data volume

`/data` holds the cached schedules and a small file naming the configured
boards, so that a board you remove from the configuration also leaves the
clock's app list. Mount a volume there: without one, each new container
starts with an empty state file, and boards removed from the configuration
are not cleaned up after a restart. To use a folder instead of a named
volume, make it writable for the container's non-root user. Outside
Docker, set `--state` (or `TIMETABLE_STATE`) to a file path; without it,
removed boards stay in the clock's list as "no data".

GTFS timetables are downloaded once a day to a temporary file in `/tmp`
(or the cache directory) and only the needed parts are kept in memory;
the stop times of the configured stops are read from the file. With a
read-only root filesystem, mount a tmpfs at `/tmp`; otherwise downloads
fall back to memory, which needs about as much RAM as the zip is large,
and boards show no timetabled trips: only realtime ones, or an error for
a board without `realtime_urls`.

## Troubleshooting

Start with `urbanist-timetable config validate`, then
`urbanist-timetable clock preview`, which fetches every board once and
prints its rows and payload without touching the clock, then names any whose
sources all failed. Add `--push` to
send them to the clock once. Run the service with
`TIMETABLE_LOG_LEVEL=debug` to log every fetch and push.

**The clock can't be reached.** Set `clock.url` to the clock's IP address:
`awtrixng-xxxxxx.local` names often don't resolve inside containers.
Check that the machine running Docker can open the clock's web UI at
that address, and that the clock runs AWTRIX NG 1.2.2 or later.

**Nothing appears on the clock.** Look for `board hidden` in the logs; its
`reason` says why. A board outside its `active_hours`, or any board during
`quiet_hours`, is hidden on purpose. The image runs in UTC unless you set
`timezone` in `[clock]`, or `TZ`, so a window like `"07:00-09:00"` may be hours off, and
so may the time in "Next 5:42". A
board with `no usable data; board not updated` in the logs has neither
fresh nor recent departures: run `departures` for its stop to see the error.
A stop whose source is often down can name a
[fallback](#a-fallback-for-each-stop) to show in the meantime.

**Times are dimmed.** They are not live predictions: they come from the
schedule, because the agency publishes no realtime feed for those trips
or a stop's [fallback](#a-fallback-for-each-stop) is standing in; or from
the last good fetch, while the source is failing. See
[Reading the display](#reading-the-display).

**"The schedule ended" or "the schedule starts".** The agency's published
schedule doesn't cover today, so its times and line names may be out of
date. While it is out of date, the service checks for a new one daily, or
hourly where the agency's server supports conditional requests, so there
is nothing to fix on your side until the agency publishes it.

**"Rate limit or monthly quota reached".** A `transitland` block has used
up its key's monthly requests. `config validate` estimates them: raise
`refresh_interval` or narrow `active_hours`, as
[transitland.md](./transitland.md) explains.

If none of this helps, open an
[issue](https://github.com/mjrossi/urbanist-timetable/issues/new/choose).
