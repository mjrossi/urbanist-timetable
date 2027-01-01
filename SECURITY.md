# Security

## Reporting a vulnerability

Please report it privately through GitHub's
[security advisories](https://github.com/mjrossi/urbanist-timetable/security/advisories/new)
rather than in a public issue.

## Model

Urbanist Timetable runs in four ways: as a command in a user's terminal, as a
service for the clock on a home network, usually in Docker on a NAS, as a web
app for one household (`serve`), on a laptop or beside the clock, and as a site
for people who are invited (`host`), on the internet. `host` reads no
configuration file: each account has one in its database. The other ways read at
most one file. All call transit APIs, the Mobility Database and Transitland (for
`agencies` and directory system IDs) and, for the clock, the clock itself. GTFS
schedules, the Mobility Database's public feed list and Transitland lookups are
cached on disk. Only `config add`, `edit`, `remove`, `tidy` and the web app
write the configuration file, and only `serve` and `host` listen on a port.

### What it trusts

- **The configuration file and its environment.** Whoever can edit
  `config.toml` or set the container's environment chooses which URLs the
  service fetches and where it pushes. For `clock run` the file is mounted
  read-only; `serve` needs write access to change it.
- **Command-line arguments**, such as `--realtime` and `--static` URLs,
  which the user typing them chooses.
- **The configured feed URLs**, including the catalog's embedded ones, to
  be the agencies they claim to be. Some agencies serve feeds over plain
  HTTP (the New York subway's schedule zip, for example), which offers no
  integrity.
- **The Mobility Database and Transitland, to name agencies' feeds.** A
  directory ID such as `mdb-2929` fetches the URLs the directory gives for
  it, and `systems ID` sends a HEAD request to its schedule. The
  Mobility Database is edited by its community, so nothing else in its
  data is trusted: see `${NAME}` below.

### What it does not trust

Feed and API contents. They are decoded defensively:

| Input | Bound |
|---|---|
| GTFS schedule zip | 512 MB download; staged in a temporary file, or kept in the cache directory when one is set, with routes, stops, trips and the calendar held in memory, and stop times only for the stops asked for. The size once decompressed is not bounded |
| Mobility Database feed list | 64 MB; `encoding/csv`, unknown columns ignored |
| GTFS-Realtime feed | 64 MB; hand-written protobuf decoder that skips unknown fields and rejects malformed lengths |
| Carris Metropolitana JSON | 32 MB |
| Metro de Lisboa JSON | 4 MB; token response 64 KB |
| Transitland JSON | 16 MB; 8 MB for `agencies` |
| Clock API replies (app list, device state) | 1 MB decoded |
| Clock error bodies | 64 KB |

Text from feeds and servers, including error messages, is printed to the
terminal without control or format characters, so it cannot drive the
terminal. Every request has a timeout. Line colors are normalized to `#RRGGBB`
before they reach the clock, and text is sent as JSON strings, never
interpreted.

## The web app

`serve` shows departures, and adds, changes and removes boards and settings. It
is meant for one household, not the public internet.

- **Who can open it.** By default only this computer (`127.0.0.1:8080`). With
  `--listen` on another address, anyone on that network can, and `serve` warns
  unless a password is set. They see your boards, which say which stops you use,
  can change them and the clock's settings, and can search, which sends requests
  to agencies and directories and can use a Transitland quota. Never forward its
  port on a router. With the configuration mounted read-only, nobody can change it.
- **What a visitor cannot change.** The clock is sent its login, and an address
  can name a variable, so a visitor who could choose both could have any key in the
  environment sent to a machine of theirs. The web app therefore never changes the
  clock's user name or password, takes only a plain address for the clock, and
  changes that only while the clock has no login and no variable in its address
  (`app.Locked`). A visitor can still point a clock without a login elsewhere on
  your network, where the boards are then sent. No request changes a `[providers]`
  section, a stop or a fallback. A new board names a system by its ID, which can add
  the section that a directory gives for it, and removing a board can remove the
  sections that only it used.
- **Two changes at once** cannot undo each other: each names the version of the
  file it was made from, and is refused if the file has changed. The version is
  keyed per process, so it tells nothing about the file.
- **The password** (`TIMETABLE_WEB_PASSWORD`) is optional HTTP basic
  authentication, for everything but `/healthz`. There is no limit on attempts, so
  use a long one. Wrong ones are logged with the addresses they came from, at most once
  a minute and never with the password. It is sent in the clear without HTTPS. For access from
  outside, use a proxy or VPN that adds HTTPS and its own login.
- **A proxy's access control** covers only what goes through the proxy. A port
  published on the home network too is open to everyone there.
- **Other websites** cannot read it by pointing a name of their own at it (DNS
  rebinding): only IP addresses, `localhost` and the hosts in
  `TIMETABLE_PUBLIC_URL` are answered. Requests from other sites that would change
  something are refused (`http.CrossOriginProtection`).
  Their requests to the API, which could spend a quota or start a download, are
  refused only over HTTPS and on `localhost`: over plain HTTP, as at
  `http://192.0.2.7:8080`, browsers do not say which site a request comes from.
- **Feed text** reaches the page only as text, and the content security policy
  allows no inline script or style and nothing from another site.
- **Answers hold no secrets.** They name variables, never values. The clock's
  login is left out, and one within its address is hidden (`configedit.Mask`).
  `/api/v1/status` also tells whether the clock runs, and the requests it is
  expected to make, but not its address. An error that is
  not known to be safe is told as "The log says why", and a server's own message
  is left out, since it could repeat a key (`explain` in `internal/httpapi`).
- **The web app takes no feed addresses**, only the IDs of systems, so a visitor
  cannot have it fetch an address of their choosing. A directory ID does fetch the
  address that the directory lists.
- At most four searched systems stay open, for 15 minutes, and answers are kept
  briefly. Schedules that are still downloading do not count, so many searches at
  once can use much memory.

## The hosted site

`host` shows the same pages to several people, over the internet. What the web app
promises above holds, with these differences.

- **Signing in.** There are no passwords. The operator makes an invitation, which works
  once, for 7 days, and a signed-in device can make a link for another, for 15 minutes.
  Whoever opens a link first is signed in. Its secret is in the part of the address that
  browsers do not send, and nothing is sent before a button is pressed, so a message's
  preview does not use it up. Ending a device's session also cancels the account's unused links.
- **Sessions** are random tokens in a cookie that only this host gets, over HTTPS, and
  that scripts cannot read. They end 180 days after their last use. The database has only
  hashes of tokens and links.
- **One account apart from another.** The account comes from the session and never from
  the request. Each has its own API server and caches, and only schedules and feeds are
  shared, which are the same for everyone (`internal/hosting`).
- **What an account can use.** Only the systems that the operator chose, without
  sections, addresses, variables or a clock (`app.Rules`, `app.CheckDocument`). Of the
  environment, the site reads only those systems' keys (`app.SiteKeys`), and answers
  name no variable.
- **Limits.** An account has at most 20 boards, of 10 stops each, and 64 KB. It has 60
  searches and changes a minute, which looking at boards does not count against. An
  address has 20 attempts to sign in a minute. The operator names the header
  that gives a visitor's address, and it must be one that the proxy always sets.
- **The log** has no names, tokens, boards or stops (`hosting.PrivateLog`).
- **What is stored:** a name, when it was invited, the boards, for each device its kind,
  when it signed in and when it was last used, and for each unused link when it ends.
  Boards say which stops someone uses. Backups have the same, and the bucket's rule
  deletes them within 30 days. Fly.io's daily snapshots of the volume are
  kept for 5.
- **The operator can see all of it,** and so can whoever has the accounts at Fly.io,
  Cloudflare or GitHub that run it. A merge to `main` changes the site.

## Secrets

- `${NAME}` in `[clock]` and `[providers.*]` settings reads an environment
  variable, so keys and passwords stay out of the file. Expansion happens
  after TOML decoding, so comments are left alone and values need no
  escaping. A variable of `[clock]` that is missing is an error that names it, and
  the clock does not start with it. Without an agency's key, only the boards that need it
  lack live times, or fail.
- The commands that write the configuration file do not write a key or
  password that they recognize (`configedit.ErrSecret`,
  `directory.CheckAddress`). In a feed's address they go by the names of
  parameters, so `config add` names the other parameters it saves; a key in
  an address's path is not noticed.
- `config tidy` keeps the old file, with any password in it, as
  `config.toml.bak`, with the same permissions.
- `config show` and the differences that commands print hide secrets
  (`configedit.Mask`): settings, headers and parameters by their names,
  credentials in addresses, and the same in comments. A secret in the text of
  a comment or in an address's path is shown, so read a difference before
  posting it.
- Secrets must not reach logs or error messages:
  - provider option errors name the unknown key, never the line
    (`catalog.Options.Decode`), because values hold expanded
    secrets by then;
  - `gtfsrt` names URLs without credentials or query strings (`redact`);
  - cached `gtfsrt` schedules are named by a SHA-256 of their URL and hold
    only the zip and its ETag and Last-Modified, never the URL or headers;
  - `transitland`, and `agencies`, send the Transitland key in the
    `apikey` header, never the URL, so request errors cannot carry it;
  - blocks written for directory systems hold `${NAME}` references, never
    key values. Directory data that holds `${` itself is dropped, and a
    directory block reads only the variables it introduced
    (`config.ExpandSettings`), so an entry cannot have another secret,
    such as `AWTRIX_PASSWORD`, sent to a host of its choosing. Key
    variables named after an agency never take a name this tool or its
    catalog reads;
  - the `tfl` app key travels in the URL's query, as the API requires;
    request errors name only the path, never the query;
  - a `gtfsrt` `api_key` travels in its realtime URLs' query, for feeds
    that take no header; errors name those URLs without the query
    (`redact`);
  - the `transitland` key, `gtfsrt` `headers` and `metrolisboa` credentials
    go only to the host first asked: on a redirect to another host, or from
    https to http, they and `Referer` are dropped
    (`upstream.KeepHeadersOnHost`, and `directory`'s own client for
    `agencies`). A `gtfsrt` block sends its `headers` to each of its
    feeds, so a directory block whose key header would reach several hosts
    says so in its comment;
  - a `transit.Problem` names the URL that answered and, after a redirect,
    the URL first asked, without credentials, query or fragment
    (`transit.NewProblem`). Both reach logs, warnings and `--json`. Their
    paths are kept, and a redirect target's path is chosen by the server,
    so a key carried in a path segment, of the configured URL or a
    redirect's, would show there; keys belong in a header or the query;
  - the clock URL may embed basic-auth credentials; logs show only its host
    (`Client.Host`), the state file its host and path (`Client.ID`), and
    URL parse errors drop the raw URL.

  New providers follow the same rules (CONTRIBUTING.md, "Adding a provider").
- The clock's basic auth is usually sent over plain HTTP, because AWTRIX NG
  serves HTTP on the LAN. Treat that password as LAN-visible.

## Container

- A static binary on Alpine, running as a non-root user.
- The default command publishes no ports; `serve` and `host` need one.
- It writes the state file in `/data`, which holds the clock's host and board names,
  never credentials; with `serve`, the configuration file; with `host`, the accounts
  (`/data/accounts.db` with `fly.toml`); and in `/data/cache` (`--cache-dir`), GTFS
  schedules, named by a hash of their URL, with the stop times read from them, the
  Mobility Database's feed list and Transitland lookups of directory IDs.
  Without a cache directory, schedules are staged as temporary files in
  `/tmp`, and with a read-only root filesystem downloads fall back to
  memory, without timetabled trips.
- Images are built by GitHub Actions, from version tags and from `main`,
  only after `just ci` passes.
