# Contributing

## Adding your city

Most agencies need **no code**. If your agency publishes a static GTFS
schedule, with or without a GTFS-Realtime `TripUpdates` feed (look it up in
the [Mobility Database](https://mobilitydatabase.org/)), the generic
`gtfsrt` provider serves it from configuration alone:

```toml
[providers.myagency]
static_url = "https://example.org/gtfs.zip"
realtime_urls = ["https://example.org/tripupdates.pb"]
```

`urbanist-timetable agencies` may already find it, and
`config add` writes the section for you. If it works, please add it to the catalog so others can use
`system = "<id>"`: copy a file in `pkg/transit/catalog/systems/`, set
`status = "community"`, pick a busy `sample_stop`, and run
`just catalog-check` (it calls the live feeds) before opening a pull
request; set `verified` to the date it passed. Add the system to the README's table.

Name the file `<agency>.toml` when the entry covers all of the agency
(`hsl`, `bart`), or `<agency>-<system>.toml` when the agency runs more than
one system (`mta-subway`). An ID must not look like a directory ID: not a
word followed by a number (`mdb-53`), and not a single letter followed by
`-` (`f-9q9-bart`). Set `agency` to the name riders know, and `name` to the
system's name within the agency, or leave `name` out. Other names that people
search for it or its city by, such as "NYC", go in `aliases`. List the entry's IDs
in the Mobility Database (`mobility_db`) and Transitland
(`transitland_feeds`) where it has them, so searches show the catalog entry
instead. Settings users must add, such as API keys, go in
`required_options`; ones it works without, such as a key that raises a
rate limit, in `optional_options`. Both are read from the environment as
`<ID>_<OPTION>`, unless `[env_names]` gives another name, as for a key that
several systems share.

## Adding a provider

Catalog entries are welcome. New provider packages are not being accepted for
now. The existing ones, and any the maintainer adds, meet these rules.

A provider package exists only where the generic GTFS-RT provider cannot
serve the agency, because:

- the agency publishes no GTFS-RT `TripUpdates`, or
- its own API is clearly better, such as realtime data the GTFS-RT feed
  lacks, or
- it aggregates many agencies behind one API, as `transitland` does.

This keeps the number of adapters small enough to maintain.

A provider must:

1. Live in `pkg/transit/providers/<name>/` and implement
   `transit.Provider` (and `transit.StopSearcher` if the API can search).
   It must be safe for concurrent use: boards that name the same provider
   block share one instance.
2. Register itself in `pkg/transit/providers/providers.go`.
3. Pass `transittest.Run` against recorded responses in its `testdata/`, or
   hand-written ones where the source's terms restrict redistribution.
   Tests must not call the live API.
4. Decode its options strictly through `registry.Options` (registering with
   `registry.RegisterConfig` does this for a config struct), and read secrets
   from configuration (where `${NAME}` references the environment), never
   from hard-coded values.
5. Keep secrets out of error messages: they reach the logs, so name URLs
   without their query strings. See [`SECURITY.md`](./SECURITY.md). Wrap
   `transit.NewProblem(resp)` for an HTTP status other than success,
   setting its `Hint` when the provider knows the fix (such as "check
   api_key"), so the terminal can explain it.
6. Return what it can with a `*transit.PartialError` when part of its data
   fails, such as one of several feeds, rather than failing the whole
   query.
7. Document its options in `config.example.toml` and
   [`docs/providers.md`](./docs/providers.md).

The `demo` provider is the reference implementation.

## Before opening a pull request

Run `just ci`, and add user-visible changes under `Unreleased` in
[`CHANGELOG.md`](./CHANGELOG.md).

## Releasing

Cut a version when users would notice: when `Unreleased` holds a change
worth installing. Fixes go out as patch versions. There is no schedule.

1. Set `version` in `cmd/urbanist-timetable/main.go` to the new version, for
   builds outside the image. In `CHANGELOG.md`, rename `Unreleased` to the
   version and date, and update the compare links. Merge both to `main`.
2. Run `just release 1.2.3`, which checks `main`, tags it and pushes the tag. The `publish`
   workflow runs `just ci`, then pushes the multi-arch image and, with
   GoReleaser, creates the GitHub release: archives for Linux, macOS and
   Windows on amd64 and arm64, `checksums.txt`, build provenance, and that
   version's `CHANGELOG.md` section as the notes. It fails if the section
   is missing. It also deploys the version to the [hosted site](./docs/hosting.md).
3. Check that the binaries report the version:
   `docker run --rm ghcr.io/mjrossi/urbanist-timetable:1.2.3 --version` on
   an arm64 machine, and `mise exec github:mjrossi/urbanist-timetable@1.2.3
   -- urbanist-timetable --version` on a Mac, both print `1.2.3`.
