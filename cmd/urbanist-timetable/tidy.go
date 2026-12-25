package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/linediff"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
)

func tidyCommand() *cli.Command {
	return &cli.Command{
		Name:  "tidy",
		Usage: "put the configuration file in order, and in the current format",
		Description: "Orders the file: settings for everything, the clock, provider sections,\n" +
			"and boards. Shortens boards with one stop, and leaves out sections that\n" +
			"verified systems do not need. Comments stay, and so does what the file\n" +
			"means.\n\n" +
			"Shows the difference and asks before saving, and keeps the old file as\n" +
			"config.toml.bak.",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "yes", Usage: "save without asking"},
			&cli.BoolFlag{Name: "stdout", Usage: "print the tidied file instead of saving it"},
		},
		Action: tidyConfig,
	}
}

func tidyConfig(ctx context.Context, c *cli.Command) error {
	path := c.String("config")
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &noConfigError{path: path, err: err}
	}
	if err != nil {
		return fmt.Errorf("config tidy: %w", err)
	}
	old := string(b)
	src, err := configedit.Tidy(old)
	if err != nil {
		return fmt.Errorf("%s cannot be tidied: %w", path, err)
	}
	file, err := config.Decode(b)
	if err != nil {
		return err
	}
	const newFormat = "v0.11 and earlier cannot read the new format: update the clock's container first, if you use one."
	w := c.Root().Writer
	if c.Bool("stdout") {
		if file.Old() {
			fmt.Fprintln(c.Root().ErrWriter, newFormat)
		}
		_, err := io.WriteString(w, src)
		return err
	}
	if src == old {
		fmt.Fprintf(w, "%s is already tidy.\n", path)
		return nil
	}
	if !c.Bool("yes") && (!isTerminal(c.Root().Reader) || !isTerminal(c.Root().ErrWriter)) {
		return newUsageError(c, "saving asks first, which needs a terminal: use --yes to save without asking, or --stdout to print the result")
	}
	bak := path + ".bak"
	if _, err := os.Lstat(bak); err == nil {
		return fmt.Errorf("%s already exists, and would be replaced: move it first", bak)
	}

	for l := range strings.Lines(linediff.Lines(configedit.Mask(old), configedit.Mask(src))) {
		fmt.Fprintln(w, termout.Clean(strings.TrimSuffix(l, "\n")))
	}
	if file.Old() {
		fmt.Fprintln(w, newFormat)
	}
	if !c.Bool("yes") {
		p := prompter{in: bufio.NewReader(c.Root().Reader), out: c.Root().ErrWriter}
		if ok, err := p.confirm(ctx, "Save this to "+path+"?"); err != nil || !ok {
			return err
		}
	}
	if err := saveWithBackup(path, bak, old, src); err != nil {
		return err
	}
	fmt.Fprintf(w, "Saved %s; the old file is %s.\n", path, bak)
	return nil
}

// notSavedError reports a file that could not be written.
type notSavedError struct {
	path string
	err  error
}

func (e *notSavedError) Error() string { return "could not save " + e.path + ": " + e.err.Error() }
func (e *notSavedError) Unwrap() error { return e.err }

// saveWithBackup writes src to path, after copying old, its contents, to
// bak, which must not exist.
func saveWithBackup(path, bak, old, src string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return &notSavedError{path, err}
	}
	if err := configedit.Create(bak, old); err != nil {
		return &notSavedError{path, err}
	}
	err = os.Chmod(bak, fi.Mode().Perm())
	if err == nil {
		err = configedit.Replace(path, old, src)
	}
	if err != nil {
		_ = os.Remove(bak)
		return &notSavedError{path, err}
	}
	return nil
}
