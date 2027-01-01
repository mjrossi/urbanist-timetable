# The web app

`urbanist-timetable serve` shows your boards in a browser, finds agencies and
stops, and changes boards and settings. It also runs the clock if you have one. It
is part of the same program as the terminal commands.

You host it yourself, and choose the stops and lines. That makes it a
departure board for a phone by the door, a spare tablet, or
[a monitor on the wall](#on-a-wall-screen). It is for one household: for a site where
several people keep their own boards, see [hosting.md](./hosting.md).

- [On a laptop](#on-a-laptop)
- [On a NAS or home server](#on-a-nas-or-home-server), with Docker
- [On Linux without Docker](#on-linux-without-docker)
- [Who can open it](#who-can-open-it): other devices, passwords, proxies
- [Using it](#using-it)
- [On a wall screen](#on-a-wall-screen)
- [With a clock](#with-a-clock)
- [Changing the file yourself](#changing-the-file-yourself)
- [Settings](#settings)
- [Troubleshooting](#troubleshooting)

## On a laptop

1. [Install the program](../README.md#in-your-terminal).
2. Run `urbanist-timetable serve`, and leave it running.
3. Open <http://127.0.0.1:8080>, choose "Find a stop", and save it as a board.

It uses the same file as the terminal commands,
`~/.config/urbanist-timetable/config.toml`, so boards from one show in the other.
Only this computer can open it. Stop it with Ctrl-C.

## On a NAS or home server

You need Docker with Compose. In a new folder:

```bash
curl -fO https://raw.githubusercontent.com/mjrossi/urbanist-timetable/main/compose.yaml
docker compose up -d
```

Then open `http://ADDRESS:8080` from any device at home, with the server's IP
address, such as `http://192.0.2.7:8080`. Choose "Find a stop" and save it as a
board. If you have a [clock](./clock.md), give its address under "Settings".
**Anyone on your network can open the page and change the boards**: see
[Who can open it](#who-can-open-it).

Keys that your agencies need, a password and a time zone go in `compose.yaml`,
which has an example of each. Run `docker compose up -d` again after changing it.

**This is its own configuration.** A `config.toml` on your laptop, which the
terminal commands there use, is another file: `config add` on the laptop does not
change what the server and its clock show.

### Bring a file, or keep a copy

`config.toml` is in a Docker volume. To put one there, or take a copy:

```bash
docker compose exec -T timetable sh -c 'cat > /config/config.toml' < config.toml
docker compose exec -T timetable cat /config/config.toml > config.backup.toml
```

### With the file in a folder

To edit the file by hand, keep it in a folder beside `compose.yaml` instead. Change
the volume `config:/config` to `./config:/config`, and take `config:` out of the
list at the end. The container's user, number 100, must be able to write there:

```bash
mkdir -p config && sudo chown -R 100:101 config
docker compose up -d
```

The file is then the container's, so use `sudo` to read or edit it.

Mount the folder, not only the file: saving puts a new file in place of the old
one, which Docker does not allow for a file mounted alone. If the folder has to
belong to you, add `user: "1000:1000"` to the service with your own numbers from
`id`, and make `/data` such a folder too.

To let nobody change boards in the browser, mount it read-only: `./config:/config:ro`.

### Updating

```bash
docker compose pull && docker compose up -d
```

Boards and settings stay. Before 1.0 a minor version may change the format of the
file, so read the [changelog](../CHANGELOG.md) first, and keep a copy of the file to
go back with. `docker compose down` stops it and keeps the boards;
`docker compose down --volumes` deletes them.

### From a clone

```bash
docker build -t urbanist-timetable .
TIMETABLE_IMAGE=urbanist-timetable docker compose up -d
```

With [the project's tools](../README.md#development), that is `just docker-build`
and `just compose-up`.

## On Linux without Docker

On a Raspberry Pi, for example. Put the program from
[Releases](https://github.com/mjrossi/urbanist-timetable/releases) at
`/usr/local/bin/urbanist-timetable`, and save this as
`/etc/systemd/system/urbanist-timetable.service`:

```ini
[Unit]
Description=Urbanist Timetable
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=/usr/local/bin/urbanist-timetable serve
Environment=TIMETABLE_LISTEN=0.0.0.0:8080
Environment=TIMETABLE_CONFIG=/var/lib/urbanist-timetable/config.toml
Environment=TIMETABLE_STATE=/var/lib/urbanist-timetable/state.json
Environment=TIMETABLE_CACHE=/var/cache/urbanist-timetable
# Keys and a password, as NAME=value lines that only root can read.
EnvironmentFile=-/etc/urbanist-timetable.env
DynamicUser=yes
StateDirectory=urbanist-timetable
CacheDirectory=urbanist-timetable
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now urbanist-timetable
journalctl -u urbanist-timetable -f
```

Then open `http://ADDRESS:8080`, as above. To change the file yourself, use `sudo` on
`/var/lib/urbanist-timetable/config.toml`.

## Who can open it

On a laptop, only that computer. For other devices, listen on the network:

```bash
urbanist-timetable serve --listen 0.0.0.0:8080
```

The Docker and systemd setups above do that already. **Everyone on your network can
then see which stops you use, and change the boards and the clock's settings.** Do
not forward the port on your router: the app is not made for the public internet.

| To | Do |
|---|---|
| Ask for a password | Set `TIMETABLE_WEB_PASSWORD`. Any user name works with it. Without HTTPS it can be read on the way |
| Let nobody change anything in the browser | Make the file's folder read-only |
| Open it from outside, or with HTTPS | Put a proxy or VPN in front, as below |

### By name, or through a proxy

This covers a reverse proxy, a Tailscale service or a tunnel. They add HTTPS, and
many add a login.

1. Have it send requests to port 8080, such as `http://127.0.0.1:8080` when it runs
   on the same computer.
2. Set `TIMETABLE_PUBLIC_URL` (or `--public-url`) to the address that you type in the
   browser, such as `https://timetable.example.org`. Any other name is refused,
   because another website could otherwise use a name of its own to read your pages.
   An IP address always works.

A proxy's login covers only what goes through it: people at home can still go
around it, by IP address. To stop that, let only the proxy reach the port. On the same
computer, leave out `--listen`, or write `"127.0.0.1:8080:8080"` under `ports` in
`compose.yaml`.

## Using it

- **Departures** has every board, in two columns where there is room. It refreshes
  every 30 seconds while it is visible, and answers are shared for 15 seconds, so
  several open pages cost the agencies little more than one.
- **Find a stop** searches by agency or city, then by stop, and shows the stop's
  departures. If it is the right one, "Keep this stop" saves it as a board, with the
  lines and destinations you want: for one direction, pick where it goes. While the
  departures cannot be had, the page tries again, and then offers to keep the stop.
  The systems that this project checks itself are listed beside the search.
- **Settings** has each board's settings, the clock's, and a button to remove a
  board. A change is saved whole or not at all, and comments in the file stay, but
  for those inside a list or a table of short names that you change. If the
  file changed since you opened the page, it says so before anything is replaced.

A few things are changed only in the file or with `config edit`: the addresses of
feeds, `[providers]` sections, a board's stop and its fallback, and the clock's login.
While the clock has a login, its address is one of them. [The security
model](../SECURITY.md#the-web-app) says why. Boards show in the order that the file has
them.

A time in italics with `*` is from the schedule, without a live prediction. A
canceled trip is struck through. A line shows as many times as its board's "Times in
a row" asks for, where they fit: six at most for a single board, four in two
columns, and two or three on a phone.

Each board has the time at its stop, with the time zone. The time at the top of the
page is when the departures were last fetched, on your device's clock and in its time
zone. The three signs beside it choose the colors: as your device is set, light, or
dark.

On a wide window, "Connected" at the right of the menu becomes "Not connected" when the
page cannot reach `serve`. On any screen, a notice then says how old the times are.
When live times are more than a minute old, the board says so. That happens when an
agency's feed stops changing, or while a slow agency's new times are on their way.
When only an agency does not answer, its board keeps its last times for up
to 10 minutes and says how old they are.

An agency that is slow to answer does not hold back the other boards: they show after
2 seconds at most. The slow board shows its last times until the new ones come, or
"Loading" when it has none from the last 10 minutes.

"Sources", at the foot of the page, says how the times are obtained: from a timetable
file, live feeds, the agency's own service, or Transitland, which limits requests.
With several sources, a small letter beside a board's name points to the one its times are
from, which is the fallback while that stands in. Settings
lists the sources too, with the requests that the clock makes to Transitland in a month.

The credits are there because many agencies ask for one;
[data.md](./data.md) explains them, and how to set your own. Lines show the name and
color in the agency's data, not its official symbols, which are trademarks.

Other programs can use the same data: see [api.md](./api.md).

## On a wall screen

Any device with a browser can show the boards all day: a monitor on a Raspberry Pi,
an old tablet, or a TV with a browser.

1. Run `serve` [on a machine that stays on](#on-a-nas-or-home-server). That can be
   the computer behind the screen.
2. On the screen, open `http://ADDRESS:8080` and make the browser full screen. A
   browser's kiosk mode does both, such as
   `chromium --kiosk http://ADDRESS:8080` on a Raspberry Pi.
3. Choose light or dark at the top of the page. Dark suits a dim room.
4. Zoom with the browser until the times can be read from where you stand.
5. Turn off sleep and the screen saver in the device's own settings. The page does
   not keep the screen awake.

The page needs nobody to touch it: it counts down every second, fetches every 30
seconds, goes on by itself after the network or `serve` was away, and shows a board
that you add or change elsewhere. Load it again after updating Urbanist Timetable, or if
the browser was opened before `serve` was running.

What it does not do yet:

- The masthead and the menu stay, and take about a third of a 1920 × 1080 screen.
- It does not scroll or turn pages. Use few boards, with a low "Times in a row" and
  only the lines you need, so that everything fits.

A view made for screens is [planned](./PLAN.md#later). Anyone at the screen can also
use the menu: to let nobody change the boards, see [Who can open it](#who-can-open-it).
If the public can see the screen, read [whose data it is](./data.md) first.

## With a clock

When the configuration has a `[clock]` address, `serve` also does what
[`clock run`](./clock.md) does. Run one or the other, not both, or each fetches the
departures and pushes them.

A board goes on the clock unless you clear "Show on the clock". The clock has room for
fewer lines and destinations than the pages: one, two or four, by
[layout](./clock.md#layouts). Where you choose the layout, a note says when a board has
more than that.

If the clock cannot start, for example because the variable of its password is not set, the
pages still work, and Settings says what is missing.

## Changing the file yourself

You can also change `config.toml` by hand, or with `config add`, `config edit` or
`config remove`. `serve` uses the change after 5 to 10 seconds, and open pages show
it at their next refresh.

- **On the clock,** only the boards that changed start again. A board that you
  removed or renamed leaves at once, or within its `remove_after` when the clock does
  not answer. One that you pointed at another stop leaves until that stop's times
  have loaded. Changing the `[clock]` table restarts every board, and changing or
  removing its address takes them off the old clock.
- **A mistake** does no harm: the pages and the clock keep the boards from before
  it, the page says so, and the log says what is wrong. The same goes for deleting
  the file. Removing every board from it does clear the clock.
- **A variable that is not set** is named on the boards that need it. The clock
  shows those boards from the timetable, or leaves them off when that needs the
  key too. A system without such a timetable, such as Metro de Lisboa, needs its key
  before its stops can be searched. Settings lists the keys that your boards use, and
  which are not set.
- **Restart `serve`** after setting a variable, since a program reads its
  environment once, and after changing one of the settings below.

## Settings

| Flag | Variable | Default |
|---|---|---|
| `--listen` | `TIMETABLE_LISTEN` | `127.0.0.1:8080` |
| `--public-url`, repeatable | `TIMETABLE_PUBLIC_URL`, separated by commas | none |
| `--password` | `TIMETABLE_WEB_PASSWORD` | none |
| `--state` | `TIMETABLE_STATE` | none; the image has one |

Set the password by its variable: other users of the computer can see flags.

API keys are read from the environment of `serve`, so set them where it runs.

## Troubleshooting

The log says more than the pages do. It has a problem with a board when it starts, changes
and ends, not at every refresh of an open page, and wrong passwords at most once a minute.

| What you see | What to do |
|---|---|
| "Urbanist Timetable does not answer to this name" | Open it by IP address, or allow the name with `--public-url` |
| "Changes from another address are refused" | A proxy does not pass on the name in your browser: set `TIMETABLE_PUBLIC_URL` to that address |
| "address already in use", or "port is already allocated" | Another program has the port: choose one with `--listen 127.0.0.1:8090`, or `TIMETABLE_PORT=8090 docker compose up -d` |
| "These settings can only be read" | The program cannot replace the file. In Docker, it can be mounted without its folder, or the folder can belong to another user: see [With the file in a folder](#with-the-file-in-a-folder) |
| "The configuration file has a mistake" | Run `urbanist-timetable config validate` and fix it. In Docker: `docker compose exec timetable urbanist-timetable config validate` |
| "… is not set where Urbanist Timetable runs" | Set that variable for `serve`, and restart |
| "The agency's timetable ended on …", or "starts on …" | The agency's published timetable does not cover today. `serve` looks for a new one [by itself](./clock.md#troubleshooting) |
| "Loading" for minutes | A schedule is downloading for the first time. Large ones, such as Helsinki's, take a while |
| "The configuration file is gone", but it is there, or a change does not show within a minute | In Docker, mount [the folder](#with-the-file-in-a-folder), not the file: the container lost sight of it when it was replaced. Otherwise, look in the log for a mistake |
