# The web app's API

`urbanist-timetable serve` answers these addresses for its own pages. You can use
them too, but they may change before version 1.0. The API only reads: it cannot
change the configuration.

```bash
curl http://127.0.0.1:8080/api/v1/departures
```

| Address | Answer |
|---|---|
| `/api/v1/departures` | Every saved board; `?board=NAME` gives one |
| `/api/v1/agencies?q=` | Systems by agency, name or place, as `agencies` finds them |
| `/api/v1/systems` | The verified systems |
| `/api/v1/systems/ID` | One system, the keys it needs and which are not set |
| `/api/v1/systems/ID/stops?q=` | Stops by name or ID, at most 50; `more` counts the rest |
| `/api/v1/systems/ID/departures?stop=` | Departures at any stop |
| `/api/v1/status` | How the configuration and the clock are doing |
| `/healthz` | `ok`, for a container's health check |

`ID` is a verified system, a directory ID such as `mdb-2929`, or a `[providers]`
section. Searches take 2 to 100 characters.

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
      "clock": "11:45",
      "window_minutes": 90,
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
- A board that could not be loaded has an `error` and no rows; the others still
  answer. `problems` are what may be missing from one that was.
- A board still `loading` after 8 seconds, as when a schedule is downloaded for
  the first time, is empty. Ask again in a few seconds.
- `next` is the first departure past the window, when there is none in it.
  `hidden` counts what the board's filters left out, when that was everything.
- `schedule_only` lists systems read without live times, and the variables to set.
- `error` says that the configuration file has a mistake. With `notice_error` the
  boards are those from before a mistake, or before the file was deleted.
- `configured` is false until there is a board.
- Show `credits` and `notice` beside the departures. See [data.md](./data.md).

Departures are kept for 15 seconds and searches for 10 minutes, so more readers
mean few more requests to the agencies.

## Status

```json
{
  "configuration": { "loaded_at": "2027-01-04T11:40:02-05:00", "unset": ["TRANSITLAND_API_KEY"] },
  "clock": { "state": "kept", "unset": ["TRANSITLAND_API_KEY"], "error": "TRANSITLAND_API_KEY is not set where Urbanist Timetable runs." },
  "quota": [{ "systems": ["ferry"], "requests_per_month": 21600, "quota": 50000, "over": false }]
}
```

- `loaded_at` is when the configuration in use was read. `error` says why a later
  one is not used, and `unset` lists variables that the environment lacks.
- The clock's `state` is `off` without a clock or boards, `running`, `not started`,
  or `kept` when it goes on with an earlier configuration. Its `error`, or the
  configuration's, says why.
- `quota` estimates the requests that the clock makes to services that limit them.

## Errors

Errors are [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problem details, with
the type `application/problem+json`:

```json
{ "status": 404, "title": "Not Found", "detail": "There is no board with this name." }
```

They never hold a key or text from the configuration file. When the reason could,
`detail` says to look in the log.
