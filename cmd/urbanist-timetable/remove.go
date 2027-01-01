package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/display"
)

func removeCommand() *cli.Command {
	return &cli.Command{
		Name:      "remove",
		Usage:     "take a board out of the configuration file",
		ArgsUsage: "BOARD",
		Description: "Shows what goes and asks before saving. Comments directly above the board,\n" +
			"and those within it, go too. If no other board uses its [providers] section,\n" +
			"asks whether to remove that as well; --yes and --stdout keep it.",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "yes", Usage: "save without asking"},
			&cli.BoolFlag{Name: "stdout", Usage: "print the file without the board instead of saving it"},
		},
		ShellComplete: completeFirst(completeBoards),
		Action: savesLast(func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != 1 {
				return newUsageError(c, "give the name of a board to remove")
			}
			path, name := c.String("config"), c.Args().First()
			old, err := readText(path)
			if err != nil {
				return err
			}
			// A value that is not valid is no reason to stop: the board may
			// be what has it. A file that does not decode cannot be edited.
			file, err := config.Decode([]byte(old))
			names := file.BoardNames()
			switch {
			case err != nil:
				return fmt.Errorf("fix %s first: %w", path, err)
			case !slices.Contains(names, name):
				return noBoardError(c, name, names)
			}
			if c.Bool("stdout") {
				src, unused, err := configedit.RemoveBoard(old, name, false)
				if err != nil {
					return err
				}
				noteUnused(c.Root().ErrWriter, unused)
				_, err = io.WriteString(c.Root().Writer, src)
				return err
			}
			if !c.Bool("yes") && !canAsk(c) {
				return errCannotAsk(c)
			}
			return removeBoard(ctx, newPrompter(c), c.Root().Writer, path, old, name, c.Bool("yes"))
		}),
	}
}

// removeBoard removes a board from the file at path, which holds old. With
// yes it asks nothing.
func removeBoard(ctx context.Context, p prompter, w io.Writer, path, old, name string, yes bool) error {
	src, unused, err := configedit.RemoveBoard(old, name, false)
	if err != nil {
		return err
	}
	showChange(w, old, src)
	if !yes {
		ok, err := p.confirm(ctx, "Remove this from "+path+"?")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(w, "Nothing was saved.")
			return nil
		}
		// Without a result, the section is written in a way that only a
		// person can remove.
		if all, _, err := configedit.RemoveBoard(old, name, true); err == nil && len(unused) > 0 {
			fmt.Fprintln(w)
			showChange(w, src, all)
			ok, err := p.confirm(ctx, "No other board uses "+sectionNames(unused, "or")+". Remove this too?")
			if err != nil {
				return err
			}
			if ok {
				src, unused = all, nil
			}
		}
	}
	if err := (app.File{Path: path, Text: old, Exists: true}).Save(src); err != nil {
		return err
	}
	fmt.Fprintf(w, "Removed board %s from %s.\n", display.Clean(name), path)
	noteUnused(w, unused)
	return nil
}

func noteUnused(w io.Writer, sections []string) {
	switch len(sections) {
	case 0:
	case 1:
		fmt.Fprintf(w, "No board uses %s any more; it stays in the file.\n", sectionNames(sections, "or"))
	default:
		fmt.Fprintf(w, "No board uses %s any more; they stay in the file.\n", sectionNames(sections, "or"))
	}
}

func sectionNames(names []string, word string) string {
	return display.Clean("[providers." + strings.Join(names, "] "+word+" [providers.") + "]")
}
