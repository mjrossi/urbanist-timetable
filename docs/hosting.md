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
- [When something is wrong](#when-something-is-wrong)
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

`mise install` installs `fly`. Run these in a clone of this repository.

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
   updates the site, and a merge to `main` does not: run that command again for a change that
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
   not check the agencies, whose problems are in `fly logs`.

   A request also starts the machine again if it has stopped after crashes, so the monitor
   does that too.

8. Invite yourself, as [below](#people), and save a board. Run the backup again, and
   [put it back](#putting-one-back) for practice. Then invite others.

## People

Run these on your computer. Each acts on the site while it runs.

| To | Command |
|---|---|
| Invite someone | `fly ssh console -C "urbanist-timetable host invite Sam"` |
| Give someone another link | `fly ssh console -C "urbanist-timetable host invite Sam --again"` |
| See who there is | `fly ssh console -C "urbanist-timetable host accounts"` |
| Sign out all of someone's devices | `fly ssh console -C "urbanist-timetable host sign-out Sam"` |
| Delete an account and its boards | `fly ssh console -C "urbanist-timetable host delete Sam --yes"` |

An invitation works once, for 7 days, and signs in whoever opens it. Send it to that person
alone. It signs in only the browser that opens it, so they should open it in the one they
normally use, not inside another app. With a signed-in device, they add others themselves,
under Settings, "Your account".
A device stays signed in until it has not been used for 180 days.

For someone who lost every device, sign out first, and then make the new link:

```bash
fly ssh console -C "urbanist-timetable host sign-out Sam"
fly ssh console -C "urbanist-timetable host invite Sam --again"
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
   gh workflow run backup.yml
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

If the site still answers, first write down who has an account, with `host accounts` as
[above](#people). Who is missing there, and is back later, was deleted.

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
`gh workflow run publish.yml` after merging it.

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

## When something is wrong

`fly logs` shows the log, and `fly status` the machine.

### A deploy was bad

Go back to an earlier image. `fly releases --image` lists those that ran. A release's is
named after its version, such as `0.15.0`, and one deployed by hand has the first 7
characters of its commit, as `sha-XXXXXXX`:

```bash
fly deploy --image ghcr.io/mjrossi/urbanist-timetable:0.15.0 --ha=false
fly status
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
fly deploy --image ghcr.io/mjrossi/urbanist-timetable:0.15.0 --ha=false
```

### Not tried yet

The `fly` commands for going back, for a site that does not start and for a snapshot follow
Fly.io's documentation and `fly` 0.5.46, but have not been run on a real site. What they do
inside the container was tried with the local image. Go back to an earlier image once before
you invite others.

## Settings

| Setting | Variable | |
|---|---|---|
| `--public-url` | `TIMETABLE_PUBLIC_URL` | Needed. The site's only address, with `https://` |
| `--system` | `TIMETABLE_SYSTEMS` | Needed. The verified systems to offer, with commas between them |
| `--database` | `TIMETABLE_DATABASE` | The file with the accounts. In a container, keep it on a volume |
| `--listen` | `TIMETABLE_LISTEN` | Where to answer, `127.0.0.1:8080` unless set |
| `--client-address` | `TIMETABLE_CLIENT_ADDRESS` | The header in which your proxy gives a visitor's address, for the limit on sign-ins. Only one that visitors cannot set themselves |

To try it on your computer, run `just host`, then `just host-invite Sam`.
