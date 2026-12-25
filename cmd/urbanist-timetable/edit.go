package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/fetch"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
	"github.com/mjrossi/urbanist-timetable/pkg/awtrix"
	"github.com/mjrossi/urbanist-timetable/pkg/transit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

func editCommand() *cli.Command {
	return &cli.Command{
		Name:      "edit",
		Usage:     "change settings by answering questions",
		ArgsUsage: "[BOARD]",
		Description: "Lists the settings of a board, or of the whole file, and asks which to\n" +
			"change. Each answer is checked. At the end it shows the difference and asks\n" +
			"before saving; Ctrl-D or Ctrl-C leaves the file as it was.",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "stdout", Usage: "print the changed file instead of saving it"},
		},
		ShellComplete: completeFirst(completeBoards),
		Action: savesLast(func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() > 1 {
				return newUsageError(c, "edit takes one board")
			}
			path, board := c.String("config"), c.Args().First()
			src, err := readText(path)
			if err != nil {
				return err
			}
			if err := checkForChange(path, src); err != nil {
				return err
			}
			file, err := config.Decode([]byte(src))
			if err != nil {
				return err
			}
			if names := file.BoardNames(); board != "" && !slices.Contains(names, board) {
				return noBoardError(c, board, names)
			}
			if !canAsk(c) {
				return newUsageError(c, "edit asks questions, which needs a terminal; without one, change %s itself", path)
			}
			dir := newDirectory(c)
			e := editor{prompter: newPrompter(c), path: path, src: src, open: func(ctx context.Context, file *config.File, system string) (transit.Provider, []string, error) {
				return openNamed(ctx, c, dir, file, system)
			}}
			return e.save(ctx, c.Root().Writer, board, c.Bool("stdout"))
		}),
	}
}

// openNamed is openNew for a system as a board in file names it.
func openNamed(ctx context.Context, c *cli.Command, dir *directory.Directory, file *config.File, name string) (p transit.Provider, missing []string, err error) {
	if _, ok := file.Blocks()[name]; ok {
		p, err = newOpener(c, dir).Open(ctx, file, name)
		return p, nil, err
	}
	sys, b, err := dir.Resolve(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	return openNew(ctx, newOpener(c, dir), file, sys, b)
}

// editor changes the settings of one file by asking.
type editor struct {
	prompter
	path string
	// src is the file with the changes so far.
	src string
	// shown is how many settings the list has numbers for.
	shown int
	// open opens a system as a board names it. missing lists the variables it
	// lacks, and with them p can be nil.
	open func(ctx context.Context, file *config.File, system string) (p transit.Provider, missing []string, err error)
}

// save asks for the changes, then saves them all or prints the result to w.
func (e *editor) save(ctx context.Context, w io.Writer, board string, stdout bool) error {
	old := e.src
	if err := e.askSettings(ctx, board); err != nil {
		return inContext("nothing was saved", err)
	}
	if stdout {
		_, err := io.WriteString(w, e.src)
		return err
	}
	if e.src == old {
		fmt.Fprintln(w, "Nothing changed.")
		return nil
	}
	fmt.Fprintln(w)
	showChange(w, old, e.src)
	ok, err := e.confirm(ctx, "Save this to "+e.path+"?")
	if err != nil {
		return inContext("nothing was saved", err)
	}
	if !ok {
		fmt.Fprintln(w, "Nothing was saved.")
		return nil
	}
	if err := configedit.Replace(e.path, old, e.src); err != nil {
		return &notSavedError{e.path, err}
	}
	fmt.Fprintf(w, "Saved %s.\n", e.path)
	file, _ := config.Decode([]byte(old))
	before := unsetIn(file)
	unset := slices.DeleteFunc(unsetIn(e.file()), func(v string) bool { return slices.Contains(before, v) })
	if len(unset) > 0 {
		fmt.Fprintf(w, "Set %s in the environment: without it, commands that use the file fail.\n", strings.Join(unset, " and "))
	}
	if e.file().HasClock() {
		fmt.Fprintln(w, "A running `clock run` reads it when it is restarted.")
	}
	return nil
}

// unsetIn lists the variables that file reads and the environment lacks.
func unsetIn(file *config.File) []string {
	_, err := file.Config(os.LookupEnv)
	var missing *config.MissingEnvError
	if errors.As(err, &missing) {
		return missing.Names
	}
	return nil
}

// file is src decoded. Every change is checked, so it decodes.
func (e *editor) file() *config.File {
	file, _ := config.Decode([]byte(e.src))
	return file
}

func (e *editor) askSettings(ctx context.Context, name string) error {
	board, err := e.askWhich(ctx, name)
	if err != nil {
		return err
	}
	stop := -1
	if board >= 0 {
		if stop, err = e.askWhichStop(ctx, board); err != nil {
			return err
		}
	}
	rename := ""
	if board >= 0 {
		rename = ", \"name\" to rename the board"
	}
	settings := e.list(board, stop)
	for {
		answer, err := e.line(ctx, fmt.Sprintf("\nSetting to change [1-%d or its name]%s, ? to list them again, or Enter to finish: ", e.shown, rename))
		if err != nil || answer == "" {
			return err
		}
		if answer == "?" {
			settings = e.list(board, stop)
			continue
		}
		if a := strings.ToLower(answer); board >= 0 && (a == "name" || a == "rename") {
			if err := e.rename(ctx, board); err != nil {
				return err
			}
			continue
		}
		s, problem := pickSetting(settings, answer)
		if problem != "" {
			fmt.Fprintln(e.out, problem)
			continue
		}
		if err := e.change(ctx, s); err != nil {
			return err
		}
	}
}

// askWhich returns the index of the board to change, or -1 for the settings
// of the whole file.
func (e *editor) askWhich(ctx context.Context, name string) (int, error) {
	rows := boardRows(e.file())
	named := func(name string) int {
		return slices.IndexFunc(rows, func(r []string) bool { return r[0] == name })
	}
	if name != "" {
		return named(name), nil
	}
	if len(rows) == 0 {
		return -1, nil
	}
	whole := len(rows) + 1
	numbered := make([][]string, len(rows))
	for i, r := range rows {
		numbered[i] = append([]string{fmt.Sprintf("%3d", i+1)}, r...)
	}
	termout.Table(e.out, numbered)
	fmt.Fprintf(e.out, "%3d  The whole file, and the clock\n", whole)
	for {
		answer, err := e.required(ctx, fmt.Sprintf("What to change [1-%d]: ", whole))
		if err != nil {
			return 0, err
		}
		if n, ok := number(answer); ok && n >= 1 && n <= whole {
			if n == whole {
				return -1, nil
			}
			return n - 1, nil
		}
		if i := named(answer); i >= 0 {
			return i, nil
		}
		fmt.Fprintf(e.out, "Give a number from 1 to %d, or a board's name.\n", whole)
	}
}

// askWhichStop returns the index of the stop to change on a board that lists
// its stops, and -1 for any other.
func (e *editor) askWhichStop(ctx context.Context, board int) (int, error) {
	stops := e.file().Boards()[board].Stops
	if len(stops) < 2 {
		return len(stops) - 1, nil
	}
	fmt.Fprintln(e.out, "\nIts stops:")
	for i, s := range stops {
		fmt.Fprintf(e.out, "%3d  %s\n", i+1, termout.Clean(s.ID))
	}
	for {
		answer, err := e.line(ctx, fmt.Sprintf("Which stop's settings to list with the board's [1-%d, or Enter for 1]: ", len(stops)))
		if err != nil {
			return 0, err
		}
		if answer == "" {
			return 0, nil
		}
		if n, ok := number(answer); ok && n >= 1 && n <= len(stops) {
			return n - 1, nil
		}
		fmt.Fprintf(e.out, "Give a number from 1 to %d.\n", len(stops))
	}
}

// list prints the settings with a number each, and returns them.
func (e *editor) list(board, stop int) []placed {
	var out []placed
	file := e.file()
	l := settingList{w: e.out, file: file, board: board, stop: -1, scope: config.ScopeFile, numbered: &out}
	if board < 0 {
		l.print("For the whole file", false)
		l.print("The clock", true)
		if len(file.Blocks()) > 0 {
			names := slices.Sorted(maps.Keys(file.Blocks()))
			verb := "is"
			if len(names) > 1 {
				verb = "are"
			}
			fmt.Fprintf(e.out, "\n%s %s changed in %s itself.\n", sectionNames(names, "and"), verb, e.path)
		}
		e.shown = len(out)
		return out
	}
	l.scope, l.stop = config.ScopeStop, stop
	heading := "Its stop"
	if n := len(file.Boards()[board].Stops); n > 0 {
		heading = fmt.Sprintf("Stop %d of %d", stop+1, n)
	}
	l.print(heading, false)
	l.scope, l.stop = config.ScopeBoard, -1
	l.print("The board", false)
	e.shown = len(out)
	if !file.HasClock() {
		l.w = io.Discard
		fmt.Fprintln(e.out, "\nThe settings for a clock are not listed, as the file has no clock's address.")
	}
	l.print("On the clock", true)
	if file.HasClock() {
		e.shown = len(out)
	}
	return out
}

// rename asks for a board's new name.
func (e *editor) rename(ctx context.Context, board int) error {
	names := e.file().BoardNames()
	old := e.file().Boards()[board].Name
	e.taken = slices.DeleteFunc(names, func(n string) bool { return n == old })
	name, err := e.askBoard(ctx, old)
	if err != nil || name == old {
		return err
	}
	src, err := configedit.Rename(e.src, board, name)
	if err != nil {
		e.refuse(err)
		return nil
	}
	e.src = src
	fmt.Fprintf(e.out, "Now name = %s\n", tomlout.String(name))
	return nil
}

// pickSetting finds a setting by its number or name. The part of the name
// after the dot will do when no other setting has it.
func pickSetting(settings []placed, answer string) (s placed, problem string) {
	if n, ok := number(answer); ok {
		if n < 1 || n > len(settings) {
			return s, fmt.Sprintf("Give a number from 1 to %d.", len(settings))
		}
		return settings[n-1], ""
	}
	answer = strings.ToLower(answer)
	var found []placed
	for _, s := range settings {
		if s.Key == answer {
			return s, ""
		}
		if strings.HasSuffix(s.Key, "."+answer) {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return s, fmt.Sprintf("There is no setting %q here.", termout.Clean(answer))
	}
	return found[0], ""
}

// text is the setting as the list shows it.
func (e *editor) text(s placed) string {
	text, _ := settingList{file: e.file(), board: s.board, stop: s.stop}.text(s.Setting)
	return termout.Clean(text)
}

// set makes changes to the place that s is in. ok is false, with the reason
// printed, when the file would not be valid.
func (e *editor) set(s placed, changes ...configedit.Change) (ok bool) {
	for i := range changes {
		changes[i].Board, changes[i].Stop = s.board, s.stop
	}
	src, err := configedit.Set(e.src, changes...)
	if err != nil {
		e.refuse(err)
		return false
	}
	e.src = src
	fmt.Fprintf(e.out, "Now %s\n", e.text(s))
	return true
}

func (e *editor) refuse(err error) {
	fmt.Fprintf(e.out, "Not changed: %s\n", strings.TrimPrefix(oneLine(err), "config: "))
	if h := hint(err); h != "" {
		fmt.Fprintln(e.out, "Hint: "+termout.Clean(h))
	}
}

// change asks for a new value of s until it is valid or none is given. The
// error is for the end of the input only.
func (e *editor) change(ctx context.Context, s placed) error {
	fmt.Fprintf(e.out, "\n%s\n%s\n", e.text(s), helpText(s.Setting))
	if err := configedit.CanSet(e.src, s.board, s.stop); err != nil {
		e.refuse(err)
		return nil
	}
	switch s.Key {
	case "system", "stop", "fallback.system", "fallback.stop":
		return e.changeStop(ctx, s)
	}
	var deps []transit.Departure
	if s.Key == "lines" {
		at := e.stopOf(s)
		deps = e.nameLines(ctx, e.provider(ctx, at.System), at.ID)
	}
	prompt := "New value"
	switch {
	case s.Key == "clock.password":
		prompt = "Name of the environment variable that holds it, not the password"
	case s.Kind == config.KindList:
		prompt += ", with commas between several"
	case s.Kind == config.KindYesNo:
		prompt += ", yes or no"
	case s.Kind == config.KindDuration:
		prompt += `, such as "90s" or "5m"`
	case s.Kind == config.KindLabels:
		prompt += ", as NAME = SHORTER NAME, with commas between several"
	}
	if s.Default != "" {
		prompt += "; - for the default"
	} else {
		prompt += "; - for none"
	}
	for {
		answer, err := e.line(ctx, prompt+"; Enter to keep it: ")
		if err != nil || answer == "" {
			return err
		}
		value := ""
		if answer != "-" {
			if value, err = parseAnswer(s.Setting, answer); err != nil {
				e.refuse(err)
				continue
			}
		}
		if !e.set(s, configedit.Change{Key: s.Key, Value: value}) {
			continue
		}
		if s.Key == "lines" {
			if absent := fetch.AbsentLines(e.stopOf(s).Lines, deps); len(absent) > 0 {
				noteAbsentLines(e.out, absent, deps)
			}
		}
		return nil
	}
}

var onlyVar = regexp.MustCompile(`^\$\{([^}]*)\}$`)

// parseAnswer is Setting.Parse with the checks that need more than the
// setting.
func parseAnswer(s config.Setting, answer string) (string, error) {
	switch s.Key {
	case "clock.password":
		name := onlyVar.ReplaceAllString(answer, "$1")
		if !directory.IsVarName(name) {
			return "", errors.New("give the name of the variable, not the password: capital letters, digits and _, such as CLOCK_PASSWORD")
		}
		return tomlout.String("${" + name + "}"), nil
	case "clock.url":
		// A reference is not known yet to be an address.
		if !strings.Contains(answer, "${") {
			if _, err := awtrix.NewClient(strings.Trim(answer, `"`)); err != nil {
				return "", err
			}
		}
	}
	return s.Parse(answer)
}

// stopOf is the stop that s belongs to, with its system.
func (e *editor) stopOf(s placed) config.Stop {
	b := e.file().Boards()[s.board]
	if s.stop < 0 {
		return b.Stop
	}
	stop := b.Stops[s.stop]
	stop.System = cmp.Or(stop.System, b.System)
	return stop
}

// provider opens a system to search it, or returns nil and says why not.
func (e *editor) provider(ctx context.Context, system string) transit.Provider {
	p, missing, err := e.open(ctx, e.file(), system)
	if err != nil {
		fmt.Fprintf(e.out, "Could not open %s: %s\n", termout.Clean(system), oneLine(err))
		return nil
	}
	if len(missing) > 0 {
		e.noteMissing(system, missing, p != nil)
	}
	return p
}

// changeStop changes a stop or a fallback, or its system and with it the
// stop: an ID means nothing in another system.
func (e *editor) changeStop(ctx context.Context, s placed) error {
	at := e.stopOf(s)
	prefix, system, id := "", at.System, at.ID
	if strings.HasPrefix(s.Key, "fallback.") {
		prefix, system, id = "fallback.", "", ""
		if at.Fallback != nil {
			system, id = at.Fallback.System, at.Fallback.ID
		}
	}
	oldSystem := system
	newSystem := ""
	if s.Key == prefix+"system" || system == "" {
		var err error
		if newSystem, err = e.askNewSystem(ctx, prefix != ""); err != nil || newSystem == "" {
			return err
		}
		if newSystem == "-" {
			e.set(s, configedit.Change{Key: "fallback"})
			return nil
		}
		system = newSystem
	}
	for {
		prov := e.provider(ctx, system)
		stop, err := e.askStop(ctx, prov, ", or Enter to change nothing")
		if err != nil || stop.ID == "" {
			return err
		}
		if system != oldSystem && id != "" {
			prov, _, _ = e.open(ctx, e.file(), oldSystem)
		}
		was := ""
		if n, ok := prov.(transit.StopNamer); ok && id != "" {
			was, _ = n.StopName(ctx, id, clock())
		}
		changes := []configedit.Change{{Key: prefix + "stop", Value: tomlout.String(stop.ID), Comment: stop.Name, Was: was}}
		if newSystem != "" {
			changes = append([]configedit.Change{{Key: prefix + "system", Value: tomlout.String(system)}}, changes...)
		}
		if !e.set(s, changes...) {
			continue
		}
		e.noteFilters(e.stopOf(s), prefix != "")
		return nil
	}
}

// askNewSystem asks for a system that a board can name. It returns "" to
// change nothing, and "-" to take a fallback out.
func (e *editor) askNewSystem(ctx context.Context, fallback bool) (string, error) {
	prompt := "New system, such as mbta"
	if fallback {
		prompt += "; - for no fallback"
	}
	for {
		answer, err := e.line(ctx, prompt+"; Enter to keep it: ")
		if err != nil || answer == "" || answer == "-" && fallback {
			return answer, err
		}
		_, inFile := e.file().Blocks()[answer]
		if _, verified := catalog.Get(answer); inFile || verified {
			return answer, nil
		}
		e.refuse(&config.UnknownSystemError{Name: answer})
	}
}

// noteFilters names the filters that were chosen for another stop.
func (e *editor) noteFilters(at config.Stop, fallback bool) {
	filters := [][]string{at.Lines, at.Headsigns, at.Directions}
	if fallback {
		filters = [][]string{at.Fallback.Lines, at.Fallback.Headsigns, at.Fallback.Directions}
	}
	var set []string
	for i, name := range []string{"lines", "headsigns", "directions"} {
		if len(filters[i]) > 0 {
			set = append(set, name)
		}
	}
	if len(set) > 0 {
		fmt.Fprintf(e.out, "Note: %s still apply; check them for the new stop.\n", strings.Join(set, " and "))
	}
}
