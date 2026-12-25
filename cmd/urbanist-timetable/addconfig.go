package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
)

func addCommand() *cli.Command {
	return &cli.Command{
		Name:  "add",
		Usage: "add a board to the configuration file",
		Description: "Asks as `config init` does, and adds the board to the end of the file.\n" +
			"A [providers] block is added only when the file has none for the\n" +
			"system. When the file sets a [clock], also asks for the board's layout\n" +
			"there. Comments and everything else in the file are kept.\n\n" +
			"   urbanist-timetable config add\n" +
			"   urbanist-timetable config add --system bart --stop MONT --name work\n" +
			"   urbanist-timetable config add --system tfl --stop 940GZZLUKSX --layout rows",
		ShellComplete: completeFlagValues(boardFlagValues),
		Flags: append(boardFlags(),
			&cli.BoolFlag{Name: "stdout", Usage: "print the whole file with the board added instead of writing it"},
		),
		Action: addConfig,
	}
}

func addConfig(ctx context.Context, c *cli.Command) error {
	path := c.String("config")
	old, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return newUsageError(c, "%s does not exist; start one with `urbanist-timetable config init`", path)
	}
	if err != nil {
		return fmt.Errorf("config add: %w", err)
	}
	if err := configedit.Check(string(old)); err != nil {
		return fmt.Errorf("fix %s first: %w", path, err)
	}
	existing, err := config.Decode(old)
	if err != nil {
		return fmt.Errorf("fix %s first: %w", path, err)
	}

	a, err := askAnswers(ctx, c, existing)
	if err != nil {
		return err
	}
	src, added, err := configedit.Append(string(old), a)
	if err != nil {
		return err
	}

	// A block already in the file is taken to be set up.
	var missing []string
	if added != "" {
		missing = missingVars(a.System)
	}
	if c.Bool("stdout") {
		if _, err := io.WriteString(c.Root().Writer, src); err != nil {
			return err
		}
		if len(missing) > 0 {
			printKeyHint(c.Root().ErrWriter, a.System, missing, "")
		}
		return nil
	}
	if err := configedit.Replace(path, src); err != nil {
		return fmt.Errorf("config add: %w", err)
	}
	w := c.Root().Writer
	fmt.Fprintf(w, "Added board %s to %s", a.Name, path)
	if added != "" {
		fmt.Fprintf(w, ", with [providers.%s]", added)
	}
	fmt.Fprintln(w, ".")
	printTry(w, a.System, missing, "urbanist-timetable departures "+a.Name)
	return nil
}
