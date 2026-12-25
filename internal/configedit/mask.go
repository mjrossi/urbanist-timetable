package configedit

import (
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
	urlUser  = regexp.MustCompile(`://(?:\\.|[^/?#\s"\\])+@`)
	urlParam = regexp.MustCompile(`([?&][^=&\s"'#]+=)((?:\\.|'+[^\s"'&#,\]}]|[^&\s"'#\\])+)`)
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
	var all []string
	for _, sec := range sections {
		all = append(all, sec.comments()...)
	}
	// Longest first, as a comment can be the start of another.
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	for _, c := range all {
		if masked := maskComment(c); masked != c {
			out = strings.ReplaceAll(out, c, masked)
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
// it, since a value there need not be quoted.
func maskComment(c string) string {
	for _, m := range setting.FindAllStringSubmatchIndex(c, -1) {
		name, value := strings.ToLower(c[m[2]:m[3]]), c[m[1]:]
		if (name == "headers" || isSecret([]string{name})) && isLiteral(strings.Trim(value, `"' `)) {
			return c[:m[1]] + hidden
		}
	}
	return c
}

// isSecret reports whether the setting with this folded key can hold a
// secret. A header can have any name.
func isSecret(key []string) bool {
	last := key[len(key)-1]
	if last == "api_key_param" {
		return false
	}
	return last == "client_id" || slices.Contains(key[:len(key)-1], "headers") ||
		slices.ContainsFunc([]string{"password", "secret", "token", "key", "auth"}, func(w string) bool { return strings.Contains(last, w) })
}

// isLiteral reports whether s has more in it than ${NAME} references.
func isLiteral(s string) bool { return envRef.ReplaceAllString(s, "") != "" }
