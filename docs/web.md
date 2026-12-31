# The web app

`urbanist-timetable serve` shows your boards in a browser, finds agencies and
stops, and runs the clock if you have one. It is part of the same program as the
terminal commands.

It shows departures and does not change anything yet: add and edit boards with
`config add` and `config edit`, or in the file. It
[follows the file](#changing-the-configuration), so there is no need to restart
it. Full instructions for Docker come with the next versions; until then, the
image's default command is still `clock run`.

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

## Changing the configuration

Save `config.toml`, by hand or with `config add`, `config edit` or
`config remove`. `serve` uses the change after 5 to 10 seconds, and open pages show
it at their next refresh.

- **On the clock,** only the boards that changed start again. A board that you
  removed or renamed leaves at once, or within its `lifetime` when the clock does
  not answer. One that you pointed at another stop leaves until that stop's times
  have loaded. Changing the `[clock]` table restarts every board, and changing or
  removing its address takes them off the old clock.
- **A mistake** does no harm: the pages and the clock keep the boards from before
  it, the page says so, and the log says what is wrong. The same goes for deleting
  the file. Removing every board from it does clear the clock.
- **A variable that is not set** is named on the boards that need it. The clock
  keeps its earlier boards until every variable is set.
- **Restart `serve`** after setting a variable, since a program reads its
  environment once, and after changing one of the settings below.

In Docker, mount the folder that holds `config.toml`, not only the file. Most
editors, and `config add`, save by putting a new file in place of the old one, and a
container with only the file mounted keeps seeing the old one:

```bash
docker run -d --name urbanist-timetable --restart unless-stopped \
  -v "$PWD/config:/config:ro" -v timetable-data:/data \
  -p 8080:8080 -e TIMETABLE_LISTEN=0.0.0.0:8080 \
  ghcr.io/mjrossi/urbanist-timetable:latest serve
```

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
| "The configuration file has a mistake" | Run `urbanist-timetable config validate` and fix it |
| "… is not set where Urbanist Timetable runs" | Set that variable for `serve`, and restart |
| "Loading" for minutes | A schedule is downloading for the first time. Large ones, such as Helsinki's, take a while |
| "The configuration file is gone", but it is there | In Docker, [mount the folder](#changing-the-configuration), not the file: the container lost sight of it when it was replaced |
| A change does not show within a minute | Look in the log for a mistake. In Docker, [mount the folder](#changing-the-configuration), not the file |
