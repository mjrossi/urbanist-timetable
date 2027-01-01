# The web app's API

`urbanist-timetable serve` answers these addresses for its own pages. You can use
them too, but they may change before version 1.0.

```bash
curl http://127.0.0.1:8080/api/v1/departures
```

| Address | Answer |
|---|---|
| `/api/v1/departures` | Every saved board; `?board=NAME` gives one |
| `/api/v1/agencies?q=` | Systems by agency, name or place, as `agencies` finds them |
| `/api/v1/systems` | The verified systems |
| `/api/v1/systems/ID` | One system, the variables of the keys it needs (`needs`), which of them are not set (`unset`), and whether its timetable works without them (`schedule_without`) |
| `/api/v1/systems/ID/stops?q=` | Stops by name or ID, at most 50; `more` counts the rest |
| `/api/v1/systems/ID/departures?stop=` | Departures at any stop |
| `/api/v1/status` | How the configuration and the clock are doing |
| `/api/v1/config` | The boards, their settings and the clock's, and what each setting means; see [Changing the configuration](#changing-the-configuration) |
| `/healthz` | `ok`, for a container's health check |

`ID` is a verified system, a directory ID such as `mdb-2929`, or a `[providers]`
section. Searches take 2 to 100 characters.

`host` answers the same addresses for who is signed in, without the clock and its settings.
Its answers name no variables, so `unset` and `keys` are absent, and its errors name no files,
but the `help` of a setting is the same as in `serve`. Its `/healthz` also checks the
database. It adds `/api/v1/session` and `/api/v1/account`, which are for its own pages. It can
also answer:

| Status | Means |
|---|---|
| 401 | Nobody is signed in |
| 403 | The link to sign in was used, has ended or is not known |
| 429 | Too many requests: `Retry-After` has the seconds to wait |
| 503 | The accounts cannot be reached now |

## Departures

```json
{
  "at": "2027-01-04T11:45:00-05:00",
  "configured": true,
  "long_waits": "time",
  "boards": [
    {
      "name": "times-square",
      "title": "Times Sq-42 St",
      "stops": ["mta-subway:127N"],
      "sources": [{ "system": "mta-subway", "title": "MTA Subway", "via": "feeds", "credit": { "text": "Data from the MTA, New York." } }],
      "clock": "11:45 EST",
      "window_minutes": 90,
      "as_of": "2027-01-04T11:44:45-05:00",
      "rows": [
        {
          "line": { "name": "1", "color": "#D82233", "mode": "metro" },
          "headsign": "South Ferry",
          "departures": [
            { "at": "2027-01-04T11:49:10-05:00", "live": true },
            { "at": "2027-01-04T11:56:00-05:00", "live": false }
          ]
        }
      ]
    }
  ],
  "credits": [{ "text": "Data from the MTA, New York.", "url": "https://www.mta.info/developers/terms-and-conditions", "label": "Terms" }],
  "notice": "Urbanist Timetable is not affiliated with or endorsed by these agencies. Times can be late, wrong or missing."
}
```

- Count waits from the top-level `at`, the server's time. Each departure's `at`
  carries the offset of the stop's time zone. `live` is false for a timetabled
  time, and `canceled` is true for a trip that will not run.
- A board's `clock` is the time at its stop, with the zone, or the
  server's own time where the stop's zone is unknown. It is absent until the
  board has loaded.
- A board's `as_of` is when its live times were known: the time in the agency's feed, or
  of the fetch where the feed has none. With several, it is the oldest. It is absent
  without live times. When it is more than a minute before the top-level `at`, say so
  beside the times: some agencies' terms ask for it. Times from `tfl` and `transitland`
  can be older than it says, by up to 30 seconds and by the `transitland` cache (5 minutes
  unless set): those count from the fetch of the board.
- A board that could not be loaded has an `error` and no rows; the others still
  answer. `problems` are what may be missing from one that was.
- A board that takes longer than 2 seconds does not hold back the others. With
  `refreshing` it has the times from before, at most 10 minutes old. With `loading`
  it has none, as when a schedule is downloaded for the first time. Ask again in a few
  seconds.
- `next` is the first departure past the window, when there is none in it.
  `hidden` counts what the board's filters left out, when that was everything.
- `sources` are the systems that the board reads, and `via` is how: `schedule`, a GTFS
  timetable alone; `feeds`, GTFS with live feeds; `service`, the agency's own API;
  `transitland`, which limits requests; or `demo`. Each has its `credit`. One with
  `fallback` is read only when a stop's own fails, and those with `used` gave the
  board's departures. A system has `via` too.
- `schedule_only` lists systems read without live times, and the variables to set.
- `error` says that the configuration file has a mistake. With `notice_error` the
  boards are those from before a mistake, or before the file was deleted.
- A `line` has an `id` where it is not the `name`. A board's `lines` can hold either.
- `configured` is false until there is a board.
- Show `credits` and `notice` beside the departures. See [data.md](./data.md).

Departures are kept for 15 seconds and searches for 10 minutes, so more readers
mean few more requests to the agencies.

## Status

```json
{
  "configuration": { "loaded_at": "2027-01-04T11:40:02-05:00", "unset": ["AWTRIX_PASSWORD", "TRANSITLAND_API_KEY"] },
  "clock": { "state": "kept", "sent": true, "unset": ["AWTRIX_PASSWORD"], "error": "AWTRIX_PASSWORD is not set where Urbanist Timetable runs." },
  "quota": [{ "systems": ["ferry"], "requests_per_month": 21600, "quota": 50000, "over": false }],
  "keys": [{ "name": "TRANSITLAND_API_KEY", "set": false }]
}
```

- `loaded_at` is when the configuration in use was read. `error` says why a later
  one is not used, and `unset` lists variables that the environment lacks.
- `keys` are the variables that the boards' systems need, whether each is set, and
  the `url` to get one where known. Never their values.
- The clock's `state` is `off` without a clock or boards, `running`, `failing` when
  it did not take the last update, `not started`, or `kept` when it goes on with an
  earlier configuration. `sent` is true once it has taken one. Its `error`, or the
  configuration's, says why.
- `quota` estimates the requests that the clock makes to services that limit them.

## Changing the configuration

| Request | Does |
|---|---|
| `POST /api/v1/boards` | Adds a board: `system` and `stop`, and if you like `name`, `lines`, `destinations`, `layout` and `on_clock` |
| `PATCH /api/v1/boards/NAME` | Changes a board: `values`, `stops` for a board that lists several, and `name` for a new name |
| `DELETE /api/v1/boards/NAME` | Removes a board; with `?sections=true`, also the `[providers]` sections that only it used |
| `PATCH /api/v1/settings` | Changes `values` for the whole file and the clock |

Each needs the version of the file that it changes, in `If-Match`. It is the
`version` and `ETag` of `/api/v1/config`, and of each answer to a change:

```bash
api=http://127.0.0.1:8080/api/v1
version=$(curl -s "$api/config" | jq -r .version)
curl -X PATCH "$api/boards/times-square" -H "If-Match: $version" \
  -H "Content-Type: application/json" -d '{"values": {"walk_time": "4m", "clock.layout": "rows"}}'
```

```json
{ "version": "\"9f2c0e6d1b7a4c35\"", "board": "times-square" }
```

- A request is saved whole or not at all, and is in use when it is answered. The
  clock follows a moment later. Comments and the rest of the file stay, but
  for comments inside a list or a table of short names that changes.
- `values` go by the setting's `key` in `/api/v1/config`, whose `kind` says what to
  give: text, a duration such as `"90s"`, a number, `true` or `false`, a list, or
  an object of short names for `labels`. `null` takes a setting out.
- `stops` has values by the stop's place, from 0: `{"stops": {"1": {"walk_time": "4m"}}}`.
- The answer has `unset` when the change needs variables that are not set,
  `unused` for `[providers]` sections that no board uses now, and `notes`.

| Status | Means |
|---|---|
| 403 | The setting can only be changed in the file, or the file cannot be written |
| 409 | The file has a mistake, or is written in a way that cannot be changed here |
| 412 | The file changed since that version: read it again |
| 422 | A value cannot be used; `field` names the setting |
| 428 | `If-Match` is missing |

Feed addresses, `[providers]` sections, the clock's login and a board's stop are
changed only in the file or with `config edit`. The [security
model](../SECURITY.md#the-web-app) says why.

## Errors

Errors are [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problem details, with
the type `application/problem+json`:

```json
{ "status": 404, "title": "Not Found", "detail": "There is no board with this name." }
```

They never hold a key or text from the configuration file. When the reason could,
`detail` says to look in the log.
