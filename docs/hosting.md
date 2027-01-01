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
  [its prices](https://fly.io/docs/about/pricing/).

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

   From now on, each merge to `main` updates the site. The token works for a year: make a
   new one the same way before it ends.

4. Point the address at it. `fly certs add` prints the DNS records to make:

   ```bash
   fly certs add timetable.mjrossi.com
   fly certs check timetable.mjrossi.com
   ```

   In Cloudflare, set these records to "DNS only". Behind Cloudflare's proxy, every visitor
   would seem to come from Cloudflare.

5. Invite yourself, as [below](#people), and save a board.

6. Set up [backups](#backups), and put one back for practice.

## People

Run these on your computer. Each acts on the site while it runs.

| To | Command |
|---|---|
| Invite someone | `fly ssh console -C "urbanist-timetable host invite Sam"` |
| Give someone who lost every device a new link | `fly ssh console -C "urbanist-timetable host invite Sam --again"` |
| See who there is | `fly ssh console -C "urbanist-timetable host accounts"` |
| Sign out all of someone's devices | `fly ssh console -C "urbanist-timetable host sign-out Sam"` |
| Delete an account and its boards | `fly ssh console -C "urbanist-timetable host delete Sam --yes"` |

An invitation works once, for 7 days, and signs in whoever opens it. Send it to that person
alone. With a signed-in device, they add others themselves, under Settings, "Your account".
A device stays signed in until it has not been used for 180 days.

## Backups

The workflow [`backup.yml`](../.github/workflows/backup.yml) copies the accounts to R2 every
night, and opens an issue if that fails. To set it up:

1. In Cloudflare, create a private R2 bucket. Under its settings, add a lifecycle rule that
   deletes objects after 30 days. The account page promises that deleted accounts are gone
   from backups by then.
2. Create an R2 API token that may read and write objects in that bucket only.
3. Give GitHub the values. Each command asks for its value:

   ```bash
   gh secret set R2_ACCOUNT_ID
   gh secret set R2_ACCESS_KEY_ID
   gh secret set R2_SECRET_ACCESS_KEY
   gh secret set R2_BUCKET
   gh workflow run backup.yml
   ```

GitHub stops scheduled workflows in a public repository after 60 days without activity, and
sends an email when it does. Turn it on again under "Actions".

A backup holds everyone's names and stops. The links and sessions in it are hashes, which
sign nobody in.

Fly.io also takes a snapshot of the volume each day, and keeps it for 5 days. For when R2
has nothing newer, `fly volumes snapshots list ID` shows them, with the ID from
`fly volumes list`.

### Putting one back

Everything since the backup is lost. Accounts that were deleted since then are back: delete
them again.

Download the file from the bucket, and run, with its name:

```bash
gunzip accounts-2027-01-31-0917.db.gz
fly ssh sftp put accounts-2027-01-31-0917.db /data/restored.db
fly ssh console -C "sh -euc 'chown app:app /data/restored.db; rm -f /data/accounts.db-wal /data/accounts.db-shm; mv /data/restored.db /data/accounts.db'"
fly machine restart
```

Then delete your copy. `just host-check` tries these steps with the local image.

## Changes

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

If something is wrong, `fly logs` shows the log, and `fly status` the machine.

## Settings

| Setting | Variable | |
|---|---|---|
| `--public-url` | `TIMETABLE_PUBLIC_URL` | Needed. The site's only address, with `https://` |
| `--system` | `TIMETABLE_SYSTEMS` | Needed. The verified systems to offer, with commas between them |
| `--database` | `TIMETABLE_DATABASE` | The file with the accounts. In a container, keep it on a volume |
| `--listen` | `TIMETABLE_LISTEN` | Where to answer, `127.0.0.1:8080` unless set |
| `--client-address` | `TIMETABLE_CLIENT_ADDRESS` | The header in which your proxy gives a visitor's address, for the limit on sign-ins. Only one that visitors cannot set themselves |

To try it on your computer, run `just host`, then `just host-invite Sam`.
