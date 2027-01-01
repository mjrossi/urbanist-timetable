# Whose data it is

The [Apache License 2.0](../LICENSE) covers this project's code. It does not
cover transit data, which belongs to the agencies and keeps their terms. Nothing
here gives you rights in that data, and this page is not legal advice.

For your own use at home there is usually little to do. If you show departures to
the public, publish them or sell something built on them, read each agency's
terms first. Following them is up to whoever runs the display.

## Credits

Each source has a credit: a sentence and, where there is one, a link to its
terms. The web app shows them under "Sources" at the foot of the page. A credit is
made from the first of these that applies:

| Source | Credit |
|---|---|
| A `credit` setting in its `[providers]` section | that text |
| A verified system | the wording kept in the catalog, in the agency's words where it asks for some |
| Read through Transitland | "Data from NAME, through Transitland.", with a link to [Transitland's terms](https://www.transit.land/terms) |
| A license that is known | "Data from NAME." or "Data from NAME, licensed CC-BY-4.0.", with a link |
| Anything else | "Data from NAME. License not stated: ask the agency before reusing it." |

NAME is the publisher that the schedule names, or its only agency.
`urbanist-timetable systems ID` shows a verified system's credit.

"License not stated" means only that neither the directory nor you gave one. The
agency's website may have terms.

## Setting them

In the source's section of `config.toml`:

```toml
[providers.example]
static_url = "https://example.org/gtfs.zip"
credit = "Data from Example Bus."
license = "CC-BY-4.0"
```

`license` is an [SPDX identifier](https://spdx.org/licenses/) or the address of
the terms. `config add` writes the one that the Mobility Database or Transitland
lists. Both lists are kept by hand and can be out of date.

## Logos and line symbols

This project includes no agency's logo, roundel or route bullet, and its
maintainers cannot license them to you. They are usually trademarks, which open
data licenses do not cover: New York's MTA, for one, licenses its
[route symbols](https://www.mta.info/doing-business-with-us/licensing-program)
separately. Lines are shown by the name and color in the agency's own data.
