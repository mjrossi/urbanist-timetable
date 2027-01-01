package hosting

import "strings"

// Browsers and systems by what their user agents contain. Many also contain the
// names of those further down.
var (
	browsers = [][2]string{
		{"Edg", "Edge"},
		{"OPR/", "Opera"},
		{"SamsungBrowser/", "Samsung Internet"},
		{"Firefox/", "Firefox"},
		{"FxiOS/", "Firefox"},
		{"CriOS/", "Chrome"},
		{"Chrome/", "Chrome"},
		{"Safari/", "Safari"},
	}
	systems = [][2]string{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"CrOS", "ChromeOS"}, {"Windows", "Windows"}, {"Macintosh", "Mac"}, {"Linux", "Linux"},
	}
)

// deviceName is enough for its owner to know a device again, and nothing more.
func deviceName(userAgent string) string {
	find := func(in [][2]string) string {
		for _, e := range in {
			if strings.Contains(userAgent, e[0]) {
				return e[1]
			}
		}
		return ""
	}
	name := find(browsers)
	if name == "" {
		name = "A browser"
	}
	if system := find(systems); system != "" {
		name += " on " + system
	}
	return name
}
