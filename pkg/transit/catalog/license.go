package catalog

import (
	"net/url"
	"regexp"
)

var spdxID = regexp.MustCompile(`^[A-Za-z0-9.+-]+$`)

// ValidLicense reports whether s names a license as a credit can show it: a
// web address, or an SPDX identifier such as CC-BY-4.0.
func ValidLicense(s string) bool { return IsLicenseURL(s) || spdxID.MatchString(s) }

// IsLicenseURL reports whether s is a web address.
func IsLicenseURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}
