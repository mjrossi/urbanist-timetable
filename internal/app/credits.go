package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// Notice goes with the credits wherever they are shown.
const Notice = "Urbanist Timetable is not affiliated with or endorsed by these agencies. Times can be late, wrong or missing."

// Transitland's terms ask for a visible credit that links to them, which
// covers the feeds behind its API too.
const transitlandTerms = "https://www.transit.land/terms"

// SearchCredit is the credit for search results from Transitland.
var SearchCredit = transit.Credit{Text: "Some results are from Transitland.", URL: transitlandTerms, Label: "Transitland terms"}

// CatalogCredit is the credit for a verified system's data, shown at now.
func CatalogCredit(s catalog.System, now time.Time) transit.Credit {
	return transit.Credit{
		Text:  strings.ReplaceAll(s.Credit, "{year}", strconv.Itoa(now.Year())),
		URL:   s.CreditURL,
		Label: "Terms",
	}
}

// Credits lists who to credit for the data of the sections of file, or the
// verified systems, called names. provs are the providers opened for them, by
// the same names; one that has not loaded its data yet cannot name its
// publisher. It makes no request.
func (a *App) Credits(file *config.File, provs map[string]transit.Provider, names []string) []transit.Credit {
	var out []transit.Credit
	for _, name := range names {
		settings, written := file.Blocks()[name]
		if !written {
			settings = map[string]any{"system": name}
		}
		who := name
		if p, ok := provs[name].(transit.Publisher); ok && p.Publisher() != "" {
			who = p.Publisher()
		}
		out = a.addCredit(out, name, settings, file.Credit(name), who)
	}
	return out
}

// SystemCredits is Credits for a system that was looked up.
func (a *App) SystemCredits(sys directory.System, b directory.Block) []transit.Credit {
	return a.addCredit(nil, "", b.Settings(), config.SourceCredit{Credit: b.Credit, License: b.License}, sys.Title())
}

func (a *App) addCredit(to []transit.Credit, name string, settings map[string]any, given config.SourceCredit, who string) []transit.Credit {
	id, typ := catalog.Identify(name, settings)
	sys, verified := catalog.Get(id)
	c := transit.Credit{Text: given.Credit}
	who = strings.TrimSuffix(who, ".")
	switch {
	case typ == "demo":
		return to
	case typ == "transitland":
		if c.Text == "" {
			c.Text = fmt.Sprintf("Data from %s, through Transitland.", who)
		}
		c.URL, c.Label = transitlandTerms, "Transitland terms"
	case given.Credit == "" && verified:
		c = CatalogCredit(sys, a.Now())
	default:
		c.URL, c.Label = licenseLink(given.License)
		switch {
		case c.Text != "":
		case given.License == "":
			c.Text = fmt.Sprintf("Data from %s. License not stated: ask the agency before reusing it.", who)
		case catalog.IsLicenseURL(given.License):
			c.Text = fmt.Sprintf("Data from %s.", who)
		default:
			c.Text = fmt.Sprintf("Data from %s, licensed %s.", who, given.License)
		}
	}
	if slices.Contains(to, c) {
		return to
	}
	return append(to, c)
}

// licenseLink is where license, a web address or an SPDX identifier, can be
// read.
func licenseLink(license string) (address, label string) {
	switch {
	case license == "" || strings.HasPrefix(license, "LicenseRef-"):
		return "", ""
	case catalog.IsLicenseURL(license):
		return license, "License"
	}
	return "https://spdx.org/licenses/" + license + ".html", "License"
}
