package configedit

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
)

const hidden = "(hidden)"

var (
	envRef = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)
	// setting finds where a comment names a setting and its value starts.
	setting = regexp.MustCompile(`([\w-]+)["']?\s*[=:]\s*`)
	// In these, \\. is an escaped character, such as a quote. Go takes the
	// last @ before the path as the end of the credentials.
	urlUser = regexp.MustCompile(`://(?:\\.|[^/?#\s"\\])+@`)
	// login finds credentials before a host without a scheme.
	login = regexp.MustCompile(`[^\s"'/:]+:[^\s"'/]+@`)
	// In a table of headers any name can hold a secret. A comment can hold
	// the start of such a table, and the rest on the lines below.
	headerLine  = regexp.MustCompile(`^#\s*["']?[\w-]+["']?\s*=\s*`)
	headersOpen = regexp.MustCompile(`headers["']?\s*(=\s*\{[^}]*$|\]\s*$)`)
	headersEnd  = regexp.MustCompile(`\}|^#\s*\[`)
	urlParam    = regexp.MustCompile(`([?&][^=&\s"'#]+=)((?:\\.|'+[^\s"'&#,\]}]|[^&\s"'#\\])+)`)
)

// Mask returns the configuration src for showing to a person: passwords,
// keys and credentials written in it are hidden, and ${NAME} references
// kept. It returns "" when src cannot be read.
func Mask(src string) string {
	out, err := rewriteKeys(src, func(key []string, _, value edit, text string) []edit {
		if slices.Equal(key, []string{"clock", "url"}) && !strings.Contains(text, "://") {
			// The clock's address works without a scheme.
			host := text
			if i := strings.IndexAny(text, "/?#"); i >= 0 {
				host = text[:i]
			}
			if at := strings.LastIndexByte(host, '@'); at >= 0 {
				value.text = tomlout.String(hidden + text[at:])
				return []edit{value}
			}
		}
		if key[0] == "boards" || !isSecret(key) || !isLiteral(text) {
			return nil
		}
		value.text = `"` + hidden + `"`
		return []edit{value}
	})
	if err != nil {
		return ""
	}
	sections, err := parseSections(out)
	if err != nil {
		return ""
	}
	masks := map[string]string{}
	inHeaders := false
	for _, sec := range sections {
		open, before := false, inHeaders
		inHeaders = slices.Contains(sec.key, "headers")
		for i, c := range sec.comments() {
			c = strings.TrimSpace(c)
			if headersEnd.MatchString(c) {
				open = false
			}
			// The comments above a section can be the last of the one before.
			masked := maskComment(c, open || i < len(sec.lead) && before || i >= len(sec.lead) && inHeaders)
			// The same comment elsewhere must not show what one place hides.
			if masks[c] == "" || masked != c {
				masks[c] = masked
			}
			open = open || headersOpen.MatchString(c)
		}
	}
	all := slices.Collect(maps.Keys(masks))
	// Longest first, as a comment can be the start of another.
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	for _, c := range all {
		if masks[c] != c {
			out = strings.ReplaceAll(out, c, masks[c])
		}
	}
	out = urlUser.ReplaceAllString(out, "://"+hidden+"@")
	return urlParam.ReplaceAllStringFunc(out, func(m string) string {
		p := urlParam.FindStringSubmatch(m)
		if !isLiteral(p[2]) {
			return m
		}
		return p[1] + hidden
	})
}

// maskComment hides the rest of a comment from the first secret written in
// it, since a value there need not be quoted. inHeaders is set for a comment
// among headers.
func maskComment(c string, inHeaders bool) string {
	if name := headerLine.FindString(c); inHeaders && name != "" && isLiteral(strings.Trim(c[len(name):], `"', `)) {
		return name + hidden
	}
	for _, m := range setting.FindAllStringSubmatchIndex(c, -1) {
		name, value := strings.ToLower(c[m[2]:m[3]]), c[m[1]:]
		if strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "http://") {
			// Such as where to get a key. Mask hides what is secret in it.
			continue
		}
		if (name == "headers" || isSecret([]string{name})) && isLiteral(strings.Trim(value, `"' `)) {
			return c[:m[1]] + hidden
		}
	}
	return login.ReplaceAllStringFunc(c, func(m string) string {
		if !isLiteral(strings.Trim(envRef.ReplaceAllString(m, ""), ":@")) {
			return m
		}
		return hidden + "@"
	})
}

// isSecret reports whether the setting with this folded key can hold a
// secret. A header can have any name.
func isSecret(key []string) bool {
	last := key[len(key)-1]
	if last == "api_key_param" {
		return false
	}
	return last == "client_id" || slices.Contains(key[:len(key)-1], "headers") ||
		slices.ContainsFunc([]string{"pass", "pwd", "secret", "token", "key", "auth"}, func(w string) bool { return strings.Contains(last, w) })
}

// isLiteral reports whether s has more in it than ${NAME} references.
func isLiteral(s string) bool { return envRef.ReplaceAllString(s, "") != "" }
