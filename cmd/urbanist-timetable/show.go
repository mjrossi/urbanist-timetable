package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
)

func showCommand() *cli.Command {
	return &cli.Command{
		Name:      "show",
		Usage:     "list the settings, their values and what they do",
		ArgsUsage: "[BOARD]",
		Description: "Without a board: the boards, and the settings for the whole file. With one:\n" +
			"every setting the board can take. Passwords written in the file are hidden.",
		ShellComplete: completeFirst(completeBoards),
		Action: func(_ context.Context, c *cli.Command) error {
			if c.Args().Len() > 1 {
				return newUsageError(c, "show takes one board")
			}
			file, err := readConfig(c, warnOn(c))
			if err != nil {
				return err
			}
			if !c.Args().Present() {
				showFile(c.Root().Writer, file)
				return nil
			}
			name := c.Args().First()
			i := slices.IndexFunc(file.Boards(), func(b config.Board) bool { return b.Name == name })
			if i < 0 {
				return newUsageError(c, "no board named %q in %s%s", name, c.String("config"), didYouMean(name, file.BoardNames()))
			}
			showBoard(c.Root().Writer, file, i)
			return nil
		},
	}
}

func showFile(w io.Writer, file *config.File) {
	if len(file.Boards()) == 0 {
		fmt.Fprintln(w, "No boards yet: add one with `urbanist-timetable config add`.")
	} else {
		fmt.Fprintln(w, "Boards:")
		rows := boardRows(file)
		for _, r := range rows {
			r[0] = "  " + r[0]
		}
		termout.Table(w, rows)
		fmt.Fprintln(w, "\n`urbanist-timetable config show BOARD` lists a board's settings.")
	}
	l := settingList{w: w, file: file, board: -1, stop: -1, scope: config.ScopeFile}
	l.print("For the whole file", false)
	l.print("The clock", true)
}

// boardRows lists each board's name, systems and stops.
func boardRows(file *config.File) [][]string {
	var rows [][]string
	for _, b := range file.Boards() {
		stops := b.Stops
		if len(stops) == 0 {
			stops = []config.Stop{b.Stop}
		}
		var systems, ids []string
		for _, s := range stops {
			if sys := cmp.Or(s.System, b.System); !slices.Contains(systems, sys) {
				systems = append(systems, sys)
			}
			ids = append(ids, s.ID)
		}
		rows = append(rows, []string{b.Name, strings.Join(systems, ", "), strings.Join(ids, ", ")})
	}
	return rows
}

func showBoard(w io.Writer, file *config.File, board int) {
	b := file.Boards()[board]
	fmt.Fprintln(w, termout.Clean(b.Name))
	l := settingList{w: w, file: file, board: board, stop: -1, scope: config.ScopeStop}
	if len(b.Stops) == 0 {
		l.print("Its stop", false)
	}
	for i := range b.Stops {
		l.stop = i
		heading := fmt.Sprintf("Stop %d of %d", i+1, len(b.Stops))
		if l.onlySet = i > 0; l.onlySet {
			heading += ", only what it sets"
		}
		l.print(heading, false)
	}
	l = settingList{w: w, file: file, board: board, stop: -1, scope: config.ScopeBoard}
	l.print("The board", false)
	l.print("On the clock", true)
}

// settingList prints the settings of one place in the file: of the file, a
// board or one of its stops, by the indexes that File.Value takes.
type settingList struct {
	w           io.Writer
	file        *config.File
	board, stop int
	scope       config.Scope
	onlySet     bool
	// numbered, when not nil, numbers the settings, and collects them.
	numbered *[]placed
}

// placed is a setting of one place in the file.
type placed struct {
	config.Setting
	board, stop int
}

// print writes the settings that are only for the clock, or the others.
func (l settingList) print(heading string, clockOnly bool) {
	if clockOnly && !l.file.HasClock() {
		heading += " (no effect: no clock address in this file)"
	}
	fmt.Fprintf(l.w, "\n%s:\n", heading)
	for _, s := range config.Settings() {
		if s.Scope != l.scope || s.ClockOnly() != clockOnly {
			continue
		}
		text, set := l.text(s)
		if !set && l.onlySet {
			continue
		}
		number := " "
		if l.numbered != nil {
			*l.numbered = append(*l.numbered, placed{Setting: s, board: l.board, stop: l.stop})
			number = fmt.Sprintf("%3d ", len(*l.numbered))
		}
		fmt.Fprintf(l.w, "%s %s\n      %s\n", number, termout.Clean(text), helpText(s))
	}
}

func helpText(s config.Setting) string {
	if len(s.Choices) == 0 {
		return s.Help
	}
	return s.Help + ` One of "` + strings.Join(s.Choices, `", "`) + `".`
}

// text is the setting with its value, or what leaving it out means.
func (l settingList) text(s config.Setting) (text string, set bool) {
	value, set := l.file.Value(l.board, l.stop, s.Key)
	note := ""
	if !set && l.stop >= 0 && s.Key == "system" {
		value, set = l.file.Value(l.board, -1, s.Key)
		note = " (from the board)"
	}
	switch {
	case set && (s.Key == "clock.active_hours" || s.Key == "clock.quiet_hours"):
		note = " (in the time zone of the TZ variable, or this computer's)"
		if zone := l.file.Timezone(l.board); zone != "" {
			note = " (" + zone + " time)"
		}
	case set:
	case s.Default != "":
		return s.Key + " = " + s.Default + " (default)", false
	default:
		return s.Key + " (not set)", false
	}
	text = s.Key + " = " + value
	if s.Scope == config.ScopeFile {
		text = configedit.Mask(text)
	}
	return text + note, true
}
