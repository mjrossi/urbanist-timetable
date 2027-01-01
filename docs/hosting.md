# Hosting a site for several people

`urbanist-timetable host` runs the web app for people you invite. Each has their own
boards, on all their devices. For one household, [`serve`](./web.md) is simpler: it
needs no accounts, and runs a clock too.

This page sets up the site that [`fly.toml`](../fly.toml) describes, on
[Fly.io](https://fly.io), with backups in [Cloudflare R2](https://developers.cloudflare.com/r2/).
Elsewhere, run the Docker image with the command `host`, the same settings, a volume at
`/data`, and a proxy that adds HTTPS.

- [Before you start](#before-you-start)
- [Setting it up](#setting-it-up)
- [People](#people)
- [Backups](#backups)
- [Changes](#changes)
- [Looking after it](#looking-after-it)
- [When something is wrong](#when-something-is-wrong)
- [Closing the site](#closing-the-site)
- [Settings](#settings)

## Before you start

- **Agencies' terms.** You show their data to others, so their terms bind you.
  [data.md](./data.md#the-hosted-site) has what was read for the systems in `fly.toml`.
  It is not legal advice.
- **Keys.** The site has one key for each agency, and everyone uses it. Request them in the
  site's name: [MTA Bus Time](https://bustime.mta.info/wiki/Developers/Index) for the
  `mta-bus-` systems, and [CTA](https://www.transitchicago.com/developers/gtfs/). Without
  one, those systems show their timetable.
- **Cost.** Fly.io charges for a machine that is always on, its volume and its traffic. See
  [its prices](https://docs.fly.io/about/pricing). Add a payment card to your account first:
  without one, Fly.io stops a machine after 5 minutes.

For a site of your own, change `app` and `TIMETABLE_PUBLIC_URL` in `fly.toml`.

## Setting it up

`mise install` installs `fly` and `just`. Run these in a clone of this repository.

1. Create the app and its volume:

   ```bash
   fly auth login
   fly apps create urbanist-timetable
   fly volumes create timetable_data --region iad --size 1
   ```

   Fly.io advises two volumes, and asks whether to go on. Answer yes, and make only this one:
   the site runs on one machine.

2. Set the keys. This reads them from what you type, so that they stay out of your shell's
   history. Write one `NAME=value` on a line, then press Ctrl-D:

   ```bash
   fly secrets import
   ```

   The names are `MTA_BUSTIME_KEY` and `CTA_API_KEY`.

3. Let GitHub deploy. The token goes straight from one command to the other:

   ```bash
   fly tokens create deploy --name github --expiry 8760h | gh secret set FLY_API_TOKEN
   gh variable set FLY_APP --body urbanist-timetable
   gh workflow run publish.yml
   ```

   The last command deploys `main`. From now on, each [release](../CONTRIBUTING.md#releasing)
   updates the site, and a merge to `main` does not: run `just site-deploy` for a change that
   cannot wait. The token works for a year: make a new one the same way before it ends.

   `FLY_APP` also turns on the nightly [backup](#backups), which fails, and opens an issue,
   until you have set it up in step 6.

4. Wait for the first deploy, which makes the machine and the site's IP addresses. Choose
   the run of `publish`, and go on when `fly status` shows one machine that is `started`,
   with its check passing:

   ```bash
   gh run watch
   fly status
   ```

5. Point the address at it. `fly certs add` prints the DNS records to make:

   ```bash
   fly certs add timetable.mjrossi.com
   fly certs check timetable.mjrossi.com
   ```

   In Cloudflare, set these records to "DNS only". Behind Cloudflare's proxy, every visitor
   would seem to come from Cloudflare.

   Go on when `https://timetable.mjrossi.com/healthz` answers `ok`.

6. Set up [backups](#backups), and run one by hand, as the last step there does. It also
   proves that GitHub's token may open a console on the machine, which a deploy does not.

7. Have the site watched. Fly.io does not tell you when it is down. Any uptime monitor will
   do: let it ask for `https://timetable.mjrossi.com/healthz` every few minutes, and write
   to you unless the answer is status 200. That address also checks the database. It does
   not check the agencies, whose problems are in the log (`just site-logs`).

   A request also starts the machine again if it has stopped after crashes, so the monitor
   does that too.

8. Invite yourself, as [below](#people), and save a board. Run the backup again, and
   [put it back](#putting-one-back) for practice. Then invite others.

## People

Run these on your computer. Each acts on the site while it runs.

| To | Command |
|---|---|
| Invite someone | `just site-invite Sam` |
| Give someone another link | `just site-invite Sam --again` |
| See who there is | `just site-accounts` |
| Sign out all of someone's devices | `just site-sign-out Sam` |
| Delete an account and its boards | `just site-delete Sam`, which asks first |

Each runs a `host` command on the site's machine. Without `just`, run it yourself, such as
`fly ssh console -C "urbanist-timetable host invite Sam"`. The others are `host accounts`,
`host sign-out Sam` and `host delete Sam --yes`.

An invitation works once, for 7 days, and signs in whoever opens it. Send it to that person
alone. It signs in only the browser that opens it, so they should open it in the one they
normally use, not inside another app. With a signed-in device, they add others themselves,
under Settings, "Your account", with a link that works once, for 15 minutes.
A device stays signed in until it has not been used for 180 days.

An account can have 20 boards. [SECURITY.md](../SECURITY.md#the-hosted-site) has the other
limits, and what the site stores.

For someone who lost every device, sign out first, and then make the new link:

```bash
just site-sign-out Sam
just site-invite Sam --again
```

The other way round, signing out cancels the new link.

## Backups

The workflow [`backup.yml`](../.github/workflows/backup.yml) copies the accounts to R2 every
night, and opens an issue if that fails. To set it up:

1. In Cloudflare, create a private R2 bucket. Under its settings, add a lifecycle rule that
   deletes objects after 29 days. Cloudflare can take a day more to delete them, and the
   account page promises that deleted accounts are gone from backups after 30 days.
2. Create an R2 API token with the permission "Object Read & Write", for that bucket only.
3. Give GitHub the values. Each command asks for its value:

   ```bash
   gh secret set R2_ACCOUNT_ID
   gh secret set R2_ACCESS_KEY_ID
   gh secret set R2_SECRET_ACCESS_KEY
   gh secret set R2_BUCKET
   ```

4. Make the first backup. Choose its run, and when it has passed, look for the file in the
   bucket:

   ```bash
   just site-backup    # or: gh workflow run backup.yml
   gh run watch
   ```

GitHub stops scheduled workflows in a public repository after 60 days without activity.
No backup is made then, and no issue opened. After a quiet month, look for a new file in the
bucket, and turn the workflow on again with `gh workflow enable backup.yml`.

A backup holds everyone's names and stops. The links and sessions in it are hashes, which
sign nobody in.

### Putting one back

Everything since the backup is lost, and what was ended since then is back:

- **Deleted accounts.** Delete them again.
- **Devices that were signed out,** also a lost one.
- **Invitations that were used,** until the 7 days from when they were made are over.
  Whoever has the message can sign in with it.

If the site still answers, first write down who has an account, from `just site-accounts`.
Who is missing there, and is back later, was deleted.

These commands need a machine that runs. If the site does not start, do
[this](#the-site-does-not-start) first. Download the file from the bucket, and run, with its
name:

```bash
gunzip accounts-2027-01-31-0917.db.gz
fly ssh sftp put accounts-2027-01-31-0917.db /data/restored.db
fly ssh console -C "sh -euc 'chown app:app /data/restored.db; rm -f /data/accounts.db-wal /data/accounts.db-shm; mv /data/restored.db /data/accounts.db'"
fly machine restart
```

Then sign out everyone who may have ended a device or used an invitation since the backup,
and send them a new link, as for [lost devices](#people). If you do not know who did, sign
out everyone. Their boards stay.

Delete your copy. `just host-check` tries the commands above with the local image.

### From a snapshot of the volume

Fly.io also takes a snapshot of the volume each day, and keeps it for 5 days. Use one when R2
has nothing newer, or when the volume itself is lost. What a backup brings back, a snapshot
does too.

A snapshot becomes a new volume, which needs a new machine. Find the IDs of the volume, its
snapshots and the machine:

```bash
fly volumes list
fly volumes snapshots list vol_OLD
fly machine list
```

Make the new volume at least as large as the old one. Then make a machine like the old one
with it, and delete the old machine:

```bash
fly volumes create timetable_data --region iad --size 1 --snapshot-id vs_SNAPSHOT
fly machine clone OLD_MACHINE --attach-volume vol_NEW
fly machine destroy OLD_MACHINE --force
```

Do not wait between the last two: until the old machine is gone, both answer, each with
accounts of its own. `clone` does not work while the old machine's host is unreachable: see
[Fly.io's page on that](https://docs.fly.io/apps/trouble-host-unavailable).

`fly status` must show one machine. When the site is right, delete the old volume, which has
everyone's stops and costs money: `fly volumes destroy vol_OLD`.

## Changes

A change to `fly.toml` or the code reaches the site with the next release, or when you run
`just site-deploy` after merging it.

- **Another key:** `fly secrets import` again. The site restarts.
- **Another system:** read its terms and add a record to [data.md](./data.md#the-hosted-site).
  Then add its ID to `TIMETABLE_SYSTEMS` in `fly.toml`, and its city to
  `internal/web/static/welcome.js`.
- **Taking a system off,** also when an agency ends its permission: remove it from the same
  places. Once that is deployed, delete what was kept of its data:

  ```bash
  fly ssh console -C "urbanist-timetable cache clear"
  fly machine restart
  ```

  Fly.io's snapshots of the volume have copies for up to 5 days more.

  The site loads the other systems again. Boards for the system stay in people's accounts,
  and say that it is not offered here.
- **Another address:** change `TIMETABLE_PUBLIC_URL`, and add a certificate and DNS records
  for it. Everyone has to sign in again, with a new link.

## Looking after it

### What to do when

The uptime monitor tells you when the site is down, and a GitHub issue when a backup failed.
Nothing tells you about the rest:

| When | What |
|---|---|
| Each month | See that the bucket has a file from last night. Run `just site-status`, and look through `just site-logs` for [warnings](#what-the-log-says). Look at Fly.io's bill |
| Each month | Run `just vuln`. If it finds something, update Go or the module, and release |
| Each half year | [Put a backup back](#putting-one-back) for practice. Read the agencies' [terms](./data.md#the-hosted-site) again |
| Before a year is over | Make a new Fly.io token for GitHub, as in [step 3](#setting-it-up). Without one, both deploys and backups fail. `fly tokens list` shows when it ends |
| When you change DNS | Keep both records of the site, A and AAAA. Fly.io needs the AAAA record to renew the certificate |

### Where things are

| What | Where | If it gets out |
|---|---|---|
| Accounts and boards | The volume `timetable_data`, its snapshots, and the R2 bucket | Tell the people: it has their names and stops. Nobody can sign in with it |
| Agencies' keys | Fly.io, `fly secrets list` | Ask the agency for a new one, and set it with `fly secrets import` |
| `FLY_API_TOKEN` | GitHub's secrets | Find its ID with `fly tokens list`, and end it with `fly tokens revoke ID`. Then make another, as in [step 3](#setting-it-up) |
| `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY` | GitHub's secrets | Delete the token in Cloudflare, make another, and set both again, as in [Backups](#backups) |
| DNS records | Cloudflare | |

GitHub and Fly.io do not show a secret again. Your accounts at Fly.io, GitHub and Cloudflare
each give access to everyone's boards, so turn on two-factor sign-in for all three.

### What people may ask

- **What do you keep about me?** The list in [SECURITY.md](../SECURITY.md#the-hosted-site).
  You can see all of it.
- **Can I have my boards, or be deleted?** Both are under Settings, "Your account". You can
  also run `just site-delete Sam`. Backups have a deleted account for up to 30 days more.
- **Can I have another name?** No command changes it. Invite them under the new name, have
  them add their boards there, and delete the old account.
- **Someone else may have my link, or my phone.** Run `just site-sign-out Sam`, and then
  `just site-invite Sam --again`.

## When something is wrong

`just site-status` shows the machine and what the site answers, and `just site-logs` the log.

### Looking inside

`just site-console` opens a shell on the machine, as root. `urbanist-timetable host --help`
there lists the site's own commands.

`just site-sql` opens the database in a SQL shell, and `just site-sql "QUERY"` runs one query.
It can only read. The tables are `accounts`, `sessions` and `links`, and times are in seconds
since 1970:

```bash
just site-sql "SELECT name, datetime(created, 'unixepoch') AS invited, length(document) AS bytes FROM accounts"
```

`document` has someone's boards, and so their stops: look at it only when you need to.
To change something, use the site's commands or pages, which check what they save.

### What the log says

The log never has names, boards or stops. These lines need you:

| Message | What to do |
|---|---|
| `the accounts cannot be used` | The database cannot be read, and the site is down. See what `err` says. If a restart does not help, [put a backup back](#putting-one-back) |
| `the accounts cannot be changed` | People see their boards, but cannot save or sign in. Most likely the disk is full, which `fly ssh console -C "df -h /data"` shows. The volume grows by itself up to the limit in `fly.toml`. Raise that, or run `fly volumes extend` |
| `an account's boards cannot be read` | Something saved earlier does not work with this version. [Go back](#a-deploy-was-bad) to the one before |
| `keys are not set, so their systems have no live times` | Set the keys in `vars` with `fly secrets import` |

These are usually an agency's problem, and end by themselves:

| Message | Meaning |
|---|---|
| `a system could not be loaded, and is tried again` | Its boards show an error until `the system is loaded now` |
| `board not loaded`, `board incomplete` | A live feed or schedule failed. `board complete again` ends it |
| `GTFS schedule waits while the earlier one is in force` | Nothing is wrong: the agency published its next timetable early |

### A deploy was bad

Go back to an earlier image. `fly releases --image` lists those that ran. A release's is
named after its version, such as `0.15.0`, and one deployed by hand has the first 7
characters of its commit, as `sha-XXXXXXX`:

```bash
just site-rollback 0.15.0
just site-status
```

If the machine had stopped, a deploy leaves it stopped: open the site, or run
`fly machine start`.

- This uses the `fly.toml` in your folder, not the one of that image. If the bad deploy
  changed it, run `git switch --detach v0.15.0` first, with the image's version or commit.
- It does not bring back keys that you changed.
- It does not undo what a new version did to the database. That is why the release before
  must be able to read the database after each migration. If it cannot, put a backup back.
- The next release deploys `main` again, so revert the bad commit there first.

### The site does not start

The console and uploads need a machine that runs. If `fly logs` says that the database
cannot be opened, have the machine sleep instead of running the site, with the same volume:

```bash
fly machine update --entrypoint "/bin/sh -c 'sleep infinity'" --skip-health-checks
```

It shows the change and asks. The site is down meanwhile. Keep a copy of the broken file,
which may have what the backup has not:

```bash
fly ssh sftp get /data/accounts.db broken.db
fly ssh sftp get /data/accounts.db-wal broken.db-wal
```

The second file holds the latest changes, and is not always there.

Then [put a backup back](#putting-one-back), but in place of `fly machine restart`, deploy
the image that the site had, from `fly releases --image`. That also ends the sleep:

```bash
just site-rollback 0.15.0
```

### Not tried yet

The `fly` commands for going back, for a site that does not start and for a snapshot follow
Fly.io's documentation and `fly` 0.5.46, but have not been run on a real site. What they do
inside the container was tried with the local image. Go back to an earlier image once before
you invite others.

## Closing the site

Tell people first, so that they can download their boards. Then:

1. Stop the deploys and backups: `gh variable delete FLY_APP`.
2. Delete the app. This also deletes its volume with all accounts, the volume's snapshots and
   the keys, and ends its charges. It cannot be undone:

   ```bash
   fly apps destroy urbanist-timetable
   ```

3. In Cloudflare, delete the R2 bucket with its backups, its API token and the DNS records.
4. Delete the secrets on GitHub: `gh secret delete FLY_API_TOKEN`, and the same for the four
   that begin with `R2_`.
5. Turn off the uptime monitor, and give up the agencies' keys if you do not need them.

## Settings

| Setting | Variable | |
|---|---|---|
| `--public-url` | `TIMETABLE_PUBLIC_URL` | Needed. The site's only address, with `https://` |
| `--system` | `TIMETABLE_SYSTEMS` | Needed. The verified systems to offer, with commas between them |
| `--database` | `TIMETABLE_DATABASE` | The file with the accounts, `accounts.db` in `~/.config/urbanist-timetable` unless set. In a container, keep it on a volume |
| `--listen` | `TIMETABLE_LISTEN` | Where to answer, `127.0.0.1:8080` unless set |
| `--client-address` | `TIMETABLE_CLIENT_ADDRESS` | The header in which your proxy gives a visitor's address, for the limit on sign-ins. Only one that visitors cannot set themselves |

To try it on your computer, run `just host`, then `just host-invite Sam`.
