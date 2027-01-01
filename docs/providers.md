# Providers

A provider reads departures from one kind of source. A
`[providers.NAME]` section in `config.toml` configures one, and boards and
commands refer to it by NAME. Write one only to tell the tool something it
does not know:

| Feed | Section |
|---|---|
| [Verified](../README.md#systems), no key, such as `mbta` | none |
| Verified, with a key, such as `cta` | none: the key is read from the variable that `systems ID` names, such as `CTA_API_KEY` |
| Not verified, no key | the feed addresses |
| Not verified, with a key | the feed addresses, with `${NAME}` for the key |

```toml
[providers.myagency]        # an agency's feeds, by address
static_url = "https://example.org/gtfs.zip"

[providers.cta]             # a verified system, with a setting of your own
api_key = "${MY_CTA_KEY}"

[providers.carris]          # another kind of provider
type = "transitland"
feed = "f-carris~pt"
api_key = "${TRANSITLAND_API_KEY}"
```

A section reads the verified system that `system` names, or the provider that
`type` names. Without either, it is `gtfsrt` if it has `static_url` or
`realtime_urls`; else the verified system or the provider it is named after.
Required keys that a verified system's section leaves out are read from the
environment.

A board's `system` finds the section with that name; else the section for that
verified system under another name; else the verified system itself. Boards
that find the same one share its downloads.

Most agencies need only `gtfsrt`. The others exist where it cannot serve
an agency, or where an API is clearly better. Transitland has a page of its
own: [transitland.md](./transitland.md).

| Provider | For |
|---|---|
| [`gtfsrt`](#gtfsrt) | Any agency with a GTFS schedule, GTFS-Realtime TripUpdates, or both |
| [`transitland`](./transitland.md) | Thousands of agencies through Transitland's API, with a monthly quota |
| [`metrolisboa`](#metrolisboa) | Metro de Lisboa, from its own API |
| [`carrismetropolitana`](#carrismetropolitana) | Carris Metropolitana buses, Lisbon metropolitan area |
| [`tfl`](#tfl) | Transport for London, from its Unified API |
| [`demo`](#demo) | Generated departures, for trying the display |

Some providers also give each departure a direction, which a stop's
`directions` filter and the clock's `group = "direction"` use:

| Provider | Direction |
|---|---|
| `gtfsrt` | The trip's `direction_id`: `"0"` or `"1"`. Which is which differs by agency |
| `tfl` | The Tube platform's compass word, such as `"Westbound"`; elsewhere `"inbound"` or `"outbound"` |
| Others | None |

`departures --json` shows each departure's `direction`, and the table
names it when a line and destination run both ways. A `directions`
filter on a provider without directions keeps nothing; there, use a
platform's stop ID instead.

## gtfsrt

Almost every agency publishes the same two open formats: a GTFS schedule,
a zip of the timetable, stops, lines and their colors; and often
GTFS-Realtime TripUpdates, a feed of predictions. `gtfsrt` reads both, so
an agency needs only its addresses.

### Getting a section

Let the tool write it:

```bash
urbanist-timetable config add       # searches, and saves a board with it
urbanist-timetable systems <id>     # prints it, with ${NAME} for any key
```

The IDs from the search, such as `mdb-2929`, also work directly as a
source for `departures` and `stops`, without a section. To try feeds you found yourself:

```bash
urbanist-timetable departures --static https://example.org/gtfs.zip \
  --realtime https://example.org/tripupdates.pb STOP_ID
```

`config add` saves them as a board and its section, with the same two flags or
by its questions. `--system` then names the section:

```bash
urbanist-timetable config add --static https://example.org/gtfs.zip \
  --realtime https://example.org/tripupdates.pb --system myagency --stop STOP_ID \
  --key-param key --key-var MYAGENCY_API_KEY   # only for feeds that need a key
```

Use `--key-header X-Api-Key` in place of `--key-param` for a key that goes in a
header. The file names the variable, not the key. An address with a key that is
recognized in it is refused, or at a terminal, changed to read the variable; a
note names any other parameters that are saved as they are. With a schedule and live
times, `--key-param` adds the key to the live times only; if the schedule needs it
too, write `${MYAGENCY_API_KEY}` in its address.

### Settings

| Setting | Meaning |
|---|---|
| `static_url` | The GTFS schedule zip. Gives line names and colors, stop names, destinations and the timetable. Needed for `stops`. |
| `realtime_urls` | GTFS-Realtime TripUpdates feeds. Agencies that split their network, like the New York subway, list several. |
| `timetable` | `false` shows only trips a feed predicts. Default `true`. |
| `shared_realtime` | `true` leaves out live trips on routes that this schedule has no trips of, for a feed that carries other systems' trips too, as New York's six bus systems share one. Needs both addresses. Default `false`, which shows every live trip, also on a route that the agency added today. |
| `headers` | Sent with every request, for feeds that need a key: `headers = { "X-Api-Key" = "${MY_KEY}" }`. |
| `api_key`, `api_key_param` | For feeds that take their key in the URL: `api_key = "${MY_KEY}"` and `api_key_param = "key"` add `?key=…` to every realtime URL. Set both or neither. |

Either URL may be left out:

- **Schedule and realtime:** timetabled trips are shown, with the
  prediction where a feed has one, so a board is not empty while no
  vehicle is near. Predicted times are bright on the clock; scheduled
  ones are dimmed, and marked `*` in the terminal.
- **Schedule only**, for an agency that publishes no TripUpdates: every
  time is from the timetable, so delays and cancellations do not show.
- **Realtime only:** lines show as bare route IDs and destinations as stop
  IDs, and `stops` cannot work.

### Stops

Stop IDs are the schedule's `stop_id`s; `stops` finds them by name, and
matches common short forms, such as "Sq" for "square". A station ID covers
all its platforms, and a platform ID, such as the New York subway's `127N`,
narrows to one direction: `stops mta-subway 127` lists the platforms. Where several
stops share a name, `stops` lists the lines leaving each and where they go.

Times in the terminal are in the stop's zone: `stop_timezone` in the
schedule, a station's for its platforms, else the agency's. Without a schedule the
zone is unknown, so your own is used and named.

A departure's destination is what the schedule says at that stop (`stop_headsign`), else
for the whole trip (`trip_headsign`), else the name of the trip's last stop. So one trip
can have different destinations along its way, as Chicago's trains around the Loop do. A
`destinations` filter needs the text that `departures` shows at your stop.

### When realtime and schedule disagree

Realtime trips are matched to the timetable by trip ID, or by route and
start time for feeds that name them that way, such as HSL's. A delay sent
without a time, or carried forward from an earlier stop, applies.

Some agencies' realtime trips do not match their schedule's at all. Then,
on lines with realtime trips, only those are shown, so a train is not
listed twice, and a warning is logged. If that warning keeps coming back,
set `timetable = false`, as the `mta-subway` system does.

### Downloads and memory

- The schedule is downloaded once and kept in the cache directory
  (`--cache-dir`). After a day it is checked with the server, which costs
  little where the server supports it, and a failed check keeps the old
  copy. `cache clear` deletes it.
- A schedule says which dates it covers: its calendar, or
  `feed_info.txt` without one, since agencies do not always update
  `feed_info.txt`. It is also checked when its last day ends, and hourly
  while today is outside those dates, once the server has answered that
  it has not changed. Meanwhile departures come with a warning that the
  schedule has ended or not yet started. With no `realtime_urls` and no
  trips planned in the board's window, the board shows that warning as an
  error rather than "No departures".
- A schedule published before it starts waits beside the one in force, also in the
  cache directory, and takes over on its first day, or when the earlier one ends.
- A cached schedule that has ended and that no run has used for a week is
  deleted, with the stop times read from it.
- The first query for a stop reads its times from the schedule (about 5
  seconds for HSL), and the result is saved, so later runs are quick.
- Realtime feeds are fetched at most every 15 seconds; boards on the same
  system share each fetch.
- Schedules up to 512 MB are read. `systems ID` and `config add` warn
  about ones over 150 MB, which a small machine such as a NAS may
  struggle with: routes, stops, trips and the calendar are held in memory.
- A key in `headers` goes only to the host it was first sent to; a
  redirect elsewhere drops it.
- When a feed answers with an error page instead of GTFS-RT, still with a
  200 status, the error says what came back (XML, JSON or HTML) and quotes
  the agency's message where it has one, such as "Invalid API key."

## metrolisboa

Metro de Lisboa publishes train wait times only through its own API, not
as GTFS-Realtime. The verified system `metro-lisboa` uses this provider.

1. Register at the [API Store](https://api.metrolisboa.pt/store/).
2. Subscribe an application to EstadoServicoML.
3. Generate production keys with the client-credentials grant.
4. Put them in the environment, never in the file:

```bash
export METRO_LISBOA_CLIENT_ID=...
export METRO_LISBOA_CLIENT_SECRET=...
```

With those set, `metro-lisboa` works everywhere: in `departures`, and as a
board's `system`.

Station IDs are two letters, such as `BC` for Baixa/Chiado;
`stops metro-lisboa chiado` finds them. Every time is a live
prediction: the API has no timetable. Lines are Azul, Amarela, Verde and
Vermelha. Data CC BY-SA 4.0, © Metropolitano de Lisboa.

The API's gateway can be down for days. Metro's GTFS schedule, `tld-716`,
uses the same station IDs, so it makes a good
[fallback](./clock.md#a-fallback-for-each-stop): `systems tld-716`
prints its section. There the lines are `Az`, `Am`, `Vd` and `Vm`.

## carrismetropolitana

Regional buses in 15 of the 18 municipalities of the Lisbon metropolitan
area, from the operator's open API. No key is needed. The verified system
`carris-metropolitana` uses this provider. Stop IDs are six digits, such as
`060001`, and each side of a road usually has its own; `stops
carris-metropolitana <words>` finds them. Times are scheduled, with the
prediction where the bus reports one. Data CC BY 4.0, © Carris
Metropolitana.

Lisbon's city buses and trams (Carris) publish no predictions this tool
can read; their schedule works through `gtfsrt` or `transitland`.

## tfl

Transport for London publishes predictions through its Unified API, not
as GTFS-Realtime. The verified system `tfl` uses this provider for the
Tube, DLR, London Overground, Elizabeth line, Tram, buses and river buses.

It works without a key, at a lower rate limit. For a clock, or several
boards, register at the [API portal](https://api-portal.tfl.gov.uk/),
subscribe to a product, and put the primary key in the environment:

```bash
export TFL_APP_KEY=...
```

`departures tfl …` picks it up, and so do boards with `system = "tfl"`. A
`[providers]` section for `tfl` has to name it: `app_key = "${TFL_APP_KEY}"`.

Stations have IDs such as `940GZZLUOXC` (Oxford Circus Underground) or
`910GBONDST` (Bond Street, Elizabeth line). Each bus stop serves one
direction and has an ID such as `490013766E`; `stops tfl
trafalgar square` lists them with their letter and direction, as in
"Charing Cross Stn / Trafalgar Square (Stop E, towards Aldwych)". The
five-digit code on a bus stop's sign, for texting, finds it too: `stops
tfl 50435`. IDs starting `490G` name a group of bus stops, which
has no arrivals of its own; `stops tfl <group ID>` lists its
stops. Every time is a live prediction: the API has no timetable. Trains
ending their trip at the stop are left out.

At a Tube station, `directions = ["Westbound"]` keeps one platform's
trains, whatever their destination. Bus stops, and rail platforms named
only by number, have `"inbound"` or `"outbound"`, which TfL assigns per
route: two routes leaving the same bus stop may differ.

Powered by TfL Open Data, under TfL's version of the
[Open Government Licence v2.0](https://tfl.gov.uk/corporate/terms-and-conditions/transport-data-service).
A display that shows the data publicly needs that attribution, and
"Contains OS data © Crown copyright and database rights 2016 and Geomni
UK Map data © and database rights [2019]".

## demo

Generated departures from fixed headways, for seeing the display work
before configuring a real source. `urbanist-timetable config example`
shows it configured:

```toml
[providers.demo]
[[providers.demo.lines]]
id = "azul"
short_name = "Azul"
color = "#0072CE"
mode = "metro"
headsign = "Santa Apolónia"
headway = "6m"      # one departure every 6 minutes
offset = "1m"
realtime = true     # every other departure shown as a live prediction, a minute late
```

Any stop ID works unless a line lists `stops`.
