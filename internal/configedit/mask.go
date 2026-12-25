package configedit

import (
	"regexp"
	"slices"
	"strings"
)

const hidden = "(hidden)"

var (
	envRef = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)
	// These find secrets in any text, as comments hold settings too.
	secretSetting = regexp.MustCompile(`(?i)([\w-]*(?:password|secret|token|key|auth)[\w-]*|client_id)(["']?\s*=\s*)("(?:\\.|[^"\\\n])*"|'[^'\n]*')`)
	urlUser       = regexp.MustCompile(`://[^/\s"'@]+@`)
	urlParam      = regexp.MustCompile(`([?&][^=&\s"'#]+=)([^&\s"'#]+)`)
)

// Mask returns the configuration src for showing to a person: passwords,
// keys and credentials written in it are hidden, and ${NAME} references
// kept. It returns "" when src cannot be read.
func Mask(src string) string {
	out, err := rewriteKeys(src, func(key []string, _, value edit, text string) []edit {
		if key[0] == "boards" || !isSecret(key) || !isLiteral(text) {
			return nil
		}
		value.text = `"` + hidden + `"`
		return []edit{value}
	})
	if err != nil {
		return ""
	}
	out = secretSetting.ReplaceAllStringFunc(out, func(m string) string {
		p := secretSetting.FindStringSubmatch(m)
		if !isSecret([]string{strings.ToLower(p[1])}) || !isLiteral(strings.Trim(p[3], `"'`)) {
			return m
		}
		return p[1] + p[2] + `"` + hidden + `"`
	})
	out = urlUser.ReplaceAllString(out, "://"+hidden+"@")
	return urlParam.ReplaceAllStringFunc(out, func(m string) string {
		p := urlParam.FindStringSubmatch(m)
		if !isLiteral(p[2]) {
			return m
		}
		return p[1] + hidden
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
		slices.ContainsFunc([]string{"password", "secret", "token", "key", "auth"}, func(w string) bool { return strings.Contains(last, w) })
}

// isLiteral reports whether s has more in it than ${NAME} references.
func isLiteral(s string) bool { return envRef.ReplaceAllString(s, "") != "" }
