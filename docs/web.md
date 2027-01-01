# The web app

`urbanist-timetable serve` shows your boards in a browser, finds agencies and
stops, and runs the clock if you have one. It is part of the same program as the
terminal commands.

It shows departures and does not change anything yet: add and edit boards with
`config add` and `config edit`, then restart it. Instructions for Docker come with
the next versions; until then, the image's default command is still `clock run`.

## On a laptop

1. [Install the program](../README.md#in-your-terminal).
2. Add a board: `urbanist-timetable config add`.
3. Run `urbanist-timetable serve`, and leave it running.
4. Open <http://127.0.0.1:8080>.

Without a board the page still opens, and "Find a stop" works. Stop it with
Ctrl-C.

## From other devices

```bash
urbanist-timetable serve --listen 0.0.0.0:8080
```

Then open `http://ADDRESS:8080`, with the computer's IP address, such as
`http://192.0.2.7:8080`.

**Anyone on your network can then open it** and see which stops you use. To ask
for a password, set it before starting:

```bash
export TIMETABLE_WEB_PASSWORD='a long password'
```

Any user name works with it. Do not forward the port on your router: the app is
not made for the public internet, and without HTTPS the password can be read on
the way.

### By name, or through a proxy

A name in the address is refused until you allow it, because another website could
otherwise use a name of its own to read your pages. Give the address as you type
it in the browser:

```bash
urbanist-timetable serve --listen 0.0.0.0:8080 --public-url https://timetable.example.org
```

This also covers a reverse proxy, a Tailscale service or a tunnel. Those add
HTTPS, and many add a login. Their login covers only what goes through them: with
`--listen 0.0.0.0:8080`, people at home can still go around it. If the proxy runs on
the same computer, leave out `--listen`.

## With a clock

When the configuration has a `[clock]` address, `serve` also does what
[`clock run`](./clock.md) does. Run one or the other, not both, or each fetches the
departures and pushes them. Pass the same `--state` file.

If the clock cannot start, for example because its password's variable is not set,
the pages still work, and the log says what is missing.

## Settings

| Flag | Variable | Default |
|---|---|---|
| `--listen` | `TIMETABLE_LISTEN` | `127.0.0.1:8080` |
| `--public-url`, repeatable | `TIMETABLE_PUBLIC_URL`, separated by commas | none |
| `--password` | `TIMETABLE_WEB_PASSWORD` | none |
| `--state` | `TIMETABLE_STATE` | none |

Set the password by its variable: other users of the computer can see flags.

`long_waits`, `show_timezone` and each board's settings work as they do in the
terminal. API keys are read from the environment of `serve`, so set them where it
runs.

## Good to know

- The pages refresh every 30 seconds while they are visible. Answers are
  shared for 15 seconds, so several open pages cost the agencies little more than
  one.
- `*` marks a time from the schedule, without a live prediction. A canceled trip
  is struck through.
- The credits under the departures are there because many agencies ask for them.
  [data.md](./data.md) explains them, and how to set your own.
- Lines show the name and color in the agency's data, not its official symbols,
  which are trademarks.
- Other programs can read the same data: see [api.md](./api.md).

## Troubleshooting

| What you see | What to do |
|---|---|
| "Urbanist Timetable does not answer to this name" | Open it by IP address, or allow the name with `--public-url` |
| "address already in use" | Another program has the port: choose one with `--listen 127.0.0.1:8090` |
| "The configuration file has a mistake" | Run `urbanist-timetable config validate`, fix it, and restart |
| "… is not set where Urbanist Timetable runs" | Set that variable for `serve`, and restart |
| "Loading" for minutes | A schedule is downloading for the first time. Large ones, such as Helsinki's, take a while |
| A new board does not show | Restart `serve` |
