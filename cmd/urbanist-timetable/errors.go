package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/registry"
)

// usageError is a mistake in how a command was called. Its hint points at
// that command's help instead of printing all of it.
type usageError struct {
	msg     string
	command string
}

func (e *usageError) Error() string { return e.msg }

func newUsageError(c *cli.Command, format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...), command: c.FullName()}
}

// sourceError is a source that could not be opened: a name that is no
// system or block, or a provider type that needs settings the command line
// cannot give.
type sourceError struct {
	name       string
	configPath string
	suggestion string
	// hasBlocks reports that the configuration has [providers] blocks,
	// which name could also have been.
	hasBlocks bool
	err       error
}

func (e *sourceError) Error() string {
	if errors.Is(e.err, registry.ErrUnknownProvider) {
		return fmt.Sprintf("unknown system %q", e.name)
	}
	return e.err.Error()
}
func (e *sourceError) Unwrap() error { return e.err }

// unknownStopsError is returned when no stop a command named exists, which
// usually means stop names were given where IDs belong.
type unknownStopsError struct {
	// source is what the commands call it, or empty when it has no name yet.
	source string
	stops  []string
	// similar is the stop ID that was probably meant, and noMatch reports
	// that searching for what was typed finds nothing.
	similar string
	noMatch bool
	err     error
}

// lookUp searches p for the one stop that was named, to say what to try
// instead. A search that would count against a quota is not made.
func (e *unknownStopsError) lookUp(ctx context.Context, p transit.Provider) {
	searcher, ok := p.(transit.StopSearcher)
	if _, metered := p.(transit.Metered); !ok || metered {
		return
	}
	found, err := searcher.SearchStops(ctx, e.stops[0])
	if err != nil {
		return
	}
	e.noMatch = len(found) == 0
	if i := slices.IndexFunc(found, func(s transit.Stop) bool { return strings.EqualFold(s.ID, e.stops[0]) }); i >= 0 && found[i].ID != e.stops[0] {
		e.similar = found[i].ID
	}
}

func (e *unknownStopsError) Error() string { return e.err.Error() }
func (e *unknownStopsError) Unwrap() error { return e.err }

// noConfigError is a configuration file a command needs but cannot find.
type noConfigError struct {
	path string
	err  error
}

func (e *noConfigError) Error() string {
	return "no configuration file at " + e.path
}
func (e *noConfigError) Unwrap() error { return e.err }

func inContext(context string, err error) error {
	return &fetch.ContextError{Context: context, Err: err}
}

// explain is err as lines for a person: one per joined error, each after
// its context. An error that carries only upstream problems is told as
// their sentences, instead of the calls that led to them. Errors can quote
// server responses, so control characters are removed.
func explain(err error) []string {
	switch e := err.(type) { //nolint:errorlint // walks every branch of the tree, which errors.As cannot
	case *fetch.ContextError:
		lines := explain(e.Err)
		for i, l := range lines {
			lines[i] = termout.Clean(e.Context) + ": " + l
		}
		return lines
	case interface{ Unwrap() []error }:
		var lines []string
		for _, err := range e.Unwrap() {
			lines = append(lines, explain(err)...)
		}
		return lines
	}
	if !onlyProblems(err) {
		return withHints(errorLines(err), err)
	}
	return []string{strings.Join(termout.Sentences(err), " ")}
}

// withHints adds a line with the hints of the upstream problems in err,
// since error text leaves them out. The lines cannot be matched to the
// problems, so the hints follow them all.
func withHints(lines []string, err error) []string {
	var hints []string
	for _, p := range transit.Problems(err) {
		if h := termout.Clean(p.Hint); h != "" && !slices.Contains(hints, h) {
			hints = append(hints, h)
		}
	}
	if len(lines) == 0 || len(hints) == 0 {
		return lines
	}
	return append(lines, "To fix: "+strings.Join(hints, "; ")+".")
}

// onlyProblems reports whether every error at the end of err's chains is
// a *transit.Problem, so its sentences leave nothing out.
func onlyProblems(err error) bool {
	switch e := err.(type) { //nolint:errorlint // walks every branch of the tree, which errors.As cannot
	case *transit.Problem:
		return true
	case interface{ Unwrap() error }:
		return onlyProblems(e.Unwrap())
	case interface{ Unwrap() []error }:
		errs := e.Unwrap()
		return len(errs) > 0 && !slices.ContainsFunc(errs, func(err error) bool { return !onlyProblems(err) })
	}
	return false
}

// printError prints err, one line per joined error, and a hint.
func printError(w io.Writer, err error) {
	lines := explain(err)
	switch len(lines) {
	case 0:
	case 1:
		fmt.Fprintf(w, "error: %s\n", lines[0])
	default:
		fmt.Fprintln(w, "error:")
		for _, l := range lines {
			fmt.Fprintf(w, "  %s\n", l)
		}
	}
	if h := hint(err); h != "" {
		fmt.Fprintln(w, "hint: "+termout.Clean(h))
	}
}

// oneLine is err explained on one line.
func oneLine(err error) string {
	lines := explain(err)
	for i := range len(lines) - 1 {
		lines[i] = strings.TrimSuffix(lines[i], ".")
	}
	return strings.Join(lines, "; ")
}

// errorLines splits err into its non-empty lines without control
// characters.
func errorLines(err error) []string {
	var lines []string
	for l := range strings.SplitSeq(err.Error(), "\n") {
		if l = strings.TrimSpace(termout.Clean(l)); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// hint suggests what fixes err, or returns "". The library's errors do not
// name commands, since programs other than this one use it.
func hint(err error) string {
	var (
		usage    *usageError
		src      *sourceError
		stops    *unknownStopsError
		noConfig *noConfigError
		missing  *catalog.MissingOptionsError
		keys     *source.MissingKeysError
		vars     *config.MissingEnvError
		notSaved *notSavedError
		unknown  *config.UnknownSystemError
		inURL    *directory.KeyInURLError
	)
	switch {
	case errors.As(err, &inURL):
		return "set the key as an environment variable, and write ${NAME} in its place; in a shell, put the address in single quotes"
	case errors.As(err, &usage):
		return fmt.Sprintf("run `%s --help`", usage.command)
	case errors.As(err, &noConfig):
		return "create one with `urbanist-timetable config add`, or see `urbanist-timetable config example`"
	case errors.Is(err, configedit.ErrOldFormat):
		return "convert it with `urbanist-timetable config tidy`, then try again"
	case errors.Is(err, configedit.ErrSecret):
		return "set it as an environment variable, and write ${NAME} in its place"
	case errors.As(err, &keys):
		h := "see `urbanist-timetable systems " + keys.ID + "`"
		if keys.KeyURL != "" {
			h = "get a key at " + keys.KeyURL + " and set the variable; " + h
		}
		return h
	case errors.As(err, &missing):
		return "run `urbanist-timetable systems " + missing.System + "`"
	case errors.As(err, &unknown):
		return "find it with `urbanist-timetable agencies <agency or city>` and add it with `urbanist-timetable config add`"
	case errors.As(err, &notSaved) && !errors.Is(err, configedit.ErrChanged):
		return "the file or its folder may be read-only, as when it is mounted in a container: use --stdout to print the result, and save it where the file comes from"
	case errors.As(err, &vars):
		if id := keysSystem(vars.Names); id != "" {
			return "see `urbanist-timetable systems " + id + "`"
		}
		return ""
	case errors.As(err, &src) && errors.Is(src, registry.ErrUnknownProvider):
		h := ""
		if src.hasBlocks {
			h = fmt.Sprintf("%q is not a [providers] block in %s either; ", src.name, src.configPath)
		}
		if src.suggestion != "" {
			h += fmt.Sprintf("did you mean %q? If not, ", src.suggestion)
		}
		return h + "find your agency's system with `urbanist-timetable agencies <agency or city>`"
	case errors.As(err, &src):
		return fmt.Sprintf("%s needs settings: add a [providers.%s] block to %s (see `urbanist-timetable config example`)", src.name, src.name, src.configPath)
	case errors.As(err, &stops) && stops.similar != "":
		return fmt.Sprintf("did you mean the stop %q?", stops.similar)
	case errors.As(err, &stops) && stops.source == "":
		return "to search the feed's stops by name, run `urbanist-timetable config add` at a terminal"
	case errors.As(err, &stops) && stops.noMatch:
		return fmt.Sprintf("find stop IDs by name with `urbanist-timetable stops %s <name>`", stops.source)
	case errors.As(err, &stops):
		return fmt.Sprintf("find stop IDs with `urbanist-timetable stops %s %s`", stops.source, strings.Join(stops.stops, " "))
	case errors.Is(err, catalog.ErrUnknownSystem):
		return "run `urbanist-timetable systems`"
	case errors.Is(err, transit.ErrUnknownStop):
		return "find stop IDs with `urbanist-timetable stops <system> <words>`"
	case unanswered(err):
		return noAnswerHint
	}
	return ""
}

// keysSystem is the first verified system that reads a key from one of the
// environment variables, or "".
func keysSystem(vars []string) string {
	systems, _ := catalog.All()
	for _, sys := range systems {
		for _, k := range sys.EnvOptions() {
			if slices.Contains(vars, sys.EnvName(k)) {
				return sys.ID
			}
		}
	}
	return ""
}

const noAnswerHint = "the server did not answer: try again later; if a system found with `urbanist-timetable agencies` keeps failing, its feed may have moved, so try another result"

// unanswered reports whether err is a server that could not be reached:
// an unknown host, a refused connection, or a timeout. Other network
// errors, such as a bad certificate or a refused redirect, are answers the
// hint would misdescribe.
func unanswered(err error) bool {
	var (
		dns *net.DNSError
		op  *net.OpError
		ne  net.Error
	)
	return errors.As(err, &dns) ||
		errors.As(err, &op) && op.Op == "dial" ||
		errors.As(err, &ne) && ne.Timeout()
}

// movedError explains a call that names old, once a subcommand and now the
// command itself. usage stands in for arguments not given. It is nil for any
// other call.
func movedError(c *cli.Command, old, usage string) error {
	if c.Args().First() != old {
		return nil
	}
	if args := c.Args().Tail(); len(args) > 0 {
		usage = strings.Join(args, " ")
	}
	return newUsageError(c, "`%s %s` is now `%s`: use `%s %s`", c.Name, old, c.Name, c.Name, usage)
}

// onUsageError replaces urfave/cli's response to a bad flag, which prints
// the whole help, with an error and a hint.
func onUsageError(_ context.Context, c *cli.Command, err error, _ bool) error {
	msg := flagValueMsg.ReplaceAllString(err.Error(), "for --$1")
	if m := undefinedFlagMsg.FindStringSubmatch(msg); m != nil {
		msg = "unknown flag --" + m[1]
		var names []string
		for _, f := range c.VisibleFlags() {
			names = append(names, f.Names()...)
		}
		if s := closest(m[1], names); s != "" {
			msg += fmt.Sprintf("; did you mean --%s?", s)
		}
	}
	return &usageError{msg: msg, command: c.FullName()}
}

// urfave/cli names flags with one dash in its messages.
var (
	flagValueMsg     = regexp.MustCompile(`for flag -+(\S+)`)
	undefinedFlagMsg = regexp.MustCompile(`^flag provided but not defined: -+(\S+)$`)
)

// unknownSubcommand is the action of a command that only groups others. It
// prints the group's help, or rejects an argument that names no subcommand.
func unknownSubcommand(_ context.Context, c *cli.Command) error {
	if !c.Args().Present() {
		if c.Root() == c {
			return cli.ShowRootCommandHelp(c)
		}
		return cli.ShowSubcommandHelp(c)
	}
	return unknownCommandError(c, c.Args().First())
}

func unknownCommandError(c *cli.Command, name string) error {
	var names []string
	for _, sub := range c.VisibleCommands() {
		names = append(names, sub.Names()...)
	}
	names = slices.DeleteFunc(names, func(n string) bool { return n == "help" || n == "h" })
	return newUsageError(c, "unknown command %q%s", name, didYouMean(name, names))
}

// withUsageHandling gives every command in the tree short usage errors, and
// every group without an action a check for unknown subcommands.
func withUsageHandling(root *cli.Command) *cli.Command {
	_ = root.Walk(func(c *cli.Command) error {
		c.OnUsageError = onUsageError
		if c.Action == nil && len(c.Commands) > 0 {
			c.Action = unknownSubcommand
		}
		return nil
	})
	return root
}
