package directory

import (
	"cmp"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/fold"
)

// Feeds describes a system by the addresses of its feeds.
type Feeds struct {
	// Name names the provider block; empty takes one from an address.
	Name string
	// Static is the GTFS schedule and Realtime the TripUpdates feeds. Both
	// may hold ${NAME} references.
	Static   string
	Realtime []string
	// KeyVar is the environment variable with the key, which goes in the
	// address as the parameter KeyParam, or in the header KeyHeader.
	KeyParam, KeyHeader, KeyVar string
}

// KeyInURLError reports an address with a key written in it. It does not
// hold the key.
type KeyInURLError struct {
	// Param is the parameter with the key, or empty for a user name or
	// password before the host.
	Param string
}

func (e *KeyInURLError) Error() string {
	if e.Param == "" {
		return "an address has a user name or password in it"
	}
	return "an address has a key in it, as " + e.Param
}

var (
	envRef    = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	envName   = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	paramName = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
	// keyParam matches the names of parameters that hold a key, without
	// their separators. Taking one too many only costs a variable.
	keyParam = regexp.MustCompile(`key|token|secret|pass|pwd|^(auth|authorization|clientid|appid|code|sig|signature|user|username)$`)
)

// FromFeeds returns the system that f describes and its provider block. Its
// errors do not repeat what f holds, which can include a key.
func FromFeeds(f Feeds) (System, Block, error) {
	addresses := slices.Clone(f.Realtime)
	if f.Static != "" {
		addresses = slices.Insert(addresses, 0, f.Static)
	}
	if len(addresses) == 0 {
		return System{}, Block{}, errors.New("give the address of a schedule, of live times, or both")
	}
	for _, a := range addresses {
		if err := CheckAddress(a); err != nil {
			return System{}, Block{}, err
		}
	}
	if err := f.checkKey(); err != nil {
		return System{}, Block{}, err
	}

	opts := map[string]any{}
	if f.Static != "" {
		opts["static_url"] = f.Static
	}
	if len(f.Realtime) > 0 {
		urls := make([]any, len(f.Realtime))
		for i, u := range f.Realtime {
			urls[i] = u
		}
		opts["realtime_urls"] = urls
	}
	ref := "${" + f.KeyVar + "}"
	switch {
	case f.KeyHeader != "":
		opts["headers"] = map[string]any{f.KeyHeader: ref}
	case f.KeyParam != "" && len(f.Realtime) > 0:
		opts["api_key"], opts["api_key_param"] = ref, f.KeyParam
	case f.KeyParam != "":
		// api_key goes only to realtime feeds.
		sep := "?"
		if strings.Contains(f.Static, "?") {
			sep = "&"
		}
		opts["static_url"] = f.Static + sep + f.KeyParam + "=" + ref
	}

	sys := System{ID: cmp.Or(fold.Slug(f.Name, '-', 32), NameFor(addresses[0])), Source: SourceGiven, Data: DataSchedule}
	if len(f.Realtime) > 0 {
		sys.Data = DataRealtime
	}
	if !hasEnvRef(f.Static) {
		sys.StaticURL = f.Static
	}
	for _, m := range envRef.FindAllStringSubmatch(strings.Join(addresses, " ")+ref, -1) {
		if !slices.Contains(sys.Needs, m[1]) {
			sys.Needs = append(sys.Needs, m[1])
		}
	}
	return sys, Block{Type: "gtfsrt", Options: opts}, nil
}

func (f Feeds) checkKey() error {
	switch {
	case f.KeyParam != "" && f.KeyHeader != "":
		return errors.New("a key goes in the address or in a header, not both")
	case f.KeyParam == "" && f.KeyHeader == "" && f.KeyVar == "":
		return nil
	case f.KeyVar == "":
		return errors.New("name the environment variable that holds the key")
	case f.KeyParam == "" && f.KeyHeader == "":
		return errors.New("say where the key goes: a parameter in the address, or a header")
	case !IsVarName(f.KeyVar):
		return errors.New("give the name of the variable, not the key: capital letters, digits and _, such as CITY_API_KEY")
	case !IsParamName(f.KeyParam + f.KeyHeader):
		return errors.New("the name of a parameter or header has only letters, digits and any of - _ . ~")
	}
	return nil
}

// CheckAddress reports an address that is not one of a server, or has a key
// written in it.
func CheckAddress(address string) error {
	if param, _, _, found := findKey(address); found {
		return &KeyInURLError{Param: param}
	}
	if strings.Contains(address, "#") {
		return errors.New("an address has no # part")
	}
	// References are no valid part of a host's address.
	u, err := url.Parse(envRef.ReplaceAllString(address, "x"))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return errors.New("an address starts with https:// or http://, then the server's name")
	}
	return nil
}

// LiteralParams names the parameters written in address, other than those of
// a key that CheckAddress finds. Any of them can still hold one.
func LiteralParams(address string) []string {
	_, query, _ := strings.Cut(address, "?")
	var names []string
	for _, pair := range strings.FieldsFunc(query, func(r rune) bool { return r == '&' || r == ';' }) {
		name, value, _ := strings.Cut(pair, "=")
		if value != "" && !hasEnvRef(value) {
			names = append(names, name)
		}
	}
	return names
}

// MoveKey returns address with the key that CheckAddress found replaced by a
// reference to variable.
func MoveKey(address, variable string) string {
	_, start, stop, found := findKey(address)
	if !found {
		return address
	}
	return address[:start] + "${" + variable + "}" + address[stop:]
}

// findKey finds the first key written in address, and the name of its
// parameter, or none for what comes before the host. It reads the text, since
// an address with references need not parse.
func findKey(address string) (param string, start, stop int, found bool) {
	literal := func(s string) bool { return strings.Trim(envRef.ReplaceAllString(s, ""), ":") != "" }
	if _, rest, ok := strings.Cut(address, "://"); ok {
		start = len(address) - len(rest)
		host := rest
		if i := strings.IndexAny(rest, "/?#"); i >= 0 {
			host = rest[:i]
		}
		if i := strings.LastIndexByte(host, '@'); i >= 0 && literal(host[:i]) {
			return "", start, start + i, true
		}
	}
	at := strings.IndexByte(address, '?') + 1
	if at == 0 {
		return "", 0, 0, false
	}
	// Some servers also separate parameters with ";".
	for _, pair := range strings.Split(strings.ReplaceAll(address[at:], ";", "&"), "&") {
		name, value, _ := strings.Cut(pair, "=")
		if n, err := url.QueryUnescape(name); err == nil {
			name = n
		}
		plain := strings.NewReplacer("-", "", "_", "", ".", "").Replace(strings.ToLower(name))
		if keyParam.MatchString(plain) && literal(value) {
			return name, at + len(pair) - len(value), at + len(pair), true
		}
		at += len(pair) + 1
	}
	return "", 0, 0, false
}

// NameFor makes a name from an address: the part of its host that says whose
// it is, as "city" in "https://data.city.co.uk/gtfs.zip".
func NameFor(address string) string {
	u, err := url.Parse(envRef.ReplaceAllString(address, "x"))
	if err != nil {
		return "feed"
	}
	labels := strings.Split(u.Hostname(), ".")
	last := len(labels) - 1
	if last == 0 || strings.Trim(labels[last], "0123456789") == "" {
		return cmp.Or(fold.Slug(u.Hostname(), '-', 32), "feed")
	}
	i := last - 1
	if i > 0 && slices.Contains([]string{"ac", "co", "com", "gov", "net", "org"}, labels[i]) {
		i--
	}
	return cmp.Or(fold.Slug(labels[i], '-', 32), "feed")
}

// KeyVarFor suggests the environment variable for the key of a block.
func KeyVarFor(name string) string {
	v := keyVar(System{ID: name})
	if !IsVarName(v) || reservedVar(v) {
		return "FEED_" + v
	}
	return v
}

// IsVarName reports whether s can name the variable that holds a key. It
// takes capitals only, because a key given by mistake would be saved as a
// name.
func IsVarName(s string) bool { return envName.MatchString(s) }

// IsParamName reports whether s can name a key's parameter or header.
func IsParamName(s string) bool { return paramName.MatchString(s) }
