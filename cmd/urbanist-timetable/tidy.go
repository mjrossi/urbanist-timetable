package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/internal/linediff"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
	"github.com/mjrossi/urbanist-timetable/internal/tomlout"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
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
		Action: savesLast(tidyConfig),
	}
}

func tidyConfig(ctx context.Context, c *cli.Command) error {
	path := c.String("config")
	old, err := readText(path)
	if err != nil {
		return err
	}
	src, err := configedit.Tidy(old)
	if err != nil {
		return fmt.Errorf("%s cannot be tidied: %w", path, err)
	}
	file, err := config.Decode([]byte(old))
	if err != nil {
		return err
	}
	noteRenamed(c.Root().ErrWriter, file, src)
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
	if !c.Bool("yes") && !canAsk(c) {
		return errCannotAsk(c)
	}
	bak := path + ".bak"
	if _, err := os.Lstat(bak); err == nil {
		return fmt.Errorf("%s already exists, and would be replaced: move it first", bak)
	}

	showChange(w, old, src)
	if file.Old() {
		fmt.Fprintln(w, newFormat)
	}
	if !c.Bool("yes") {
		ok, err := newPrompter(c).confirm(ctx, "Save this to "+path+"?")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(w, "Nothing was saved.")
			return nil
		}
	}
	if err := saveWithBackup(path, bak, old, src); err != nil {
		return err
	}
	fmt.Fprintf(w, "Saved %s; the old file is %s.\n", path, bak)
	return nil
}

// noteRenamed names the sections that src, the tidied file, leaves out, as
// commands such as departures take a section's name too.
func noteRenamed(w io.Writer, old *config.File, src string) {
	tidied, _ := config.Decode([]byte(src))
	for _, name := range slices.Sorted(maps.Keys(old.Blocks())) {
		if _, left := tidied.Blocks()[name]; left {
			continue
		}
		if id, _ := catalog.Identify(name, old.Blocks()[name]); id != name {
			fmt.Fprintf(w, "note: without [providers.%s], commands such as `departures %s` need %s in its place\n", termout.Clean(name), termout.Clean(name), id)
			if strings.Contains(src, tomlout.String(name)) {
				fmt.Fprintf(w, "note: a comment still names %s, perhaps in a board that is commented out: write system = %s there\n", tomlout.String(name), tomlout.String(id))
			}
		}
	}
}

// savesLast is action, which saves as its last step, saying so when it is
// interrupted before that.
func savesLast(action cli.ActionFunc) cli.ActionFunc {
	return func(ctx context.Context, c *cli.Command) error {
		err := action(ctx, c)
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(c.Root().ErrWriter, "Nothing was saved.")
		}
		return err
	}
}

// readText reads the configuration file for a command that changes it.
func readText(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", &noConfigError{path: path, err: err}
	}
	return string(b), err
}

// showChange prints how src differs from old, with secrets hidden.
func showChange(w io.Writer, old, src string) {
	for l := range strings.Lines(linediff.Lines(configedit.Mask(old), configedit.Mask(src))) {
		fmt.Fprintln(w, termout.Clean(strings.TrimSuffix(l, "\n")))
	}
}

// canAsk reports whether there is a terminal to ask questions at.
func canAsk(c *cli.Command) bool {
	return isTerminal(c.Root().Reader) && isTerminal(c.Root().ErrWriter)
}

func errCannotAsk(c *cli.Command) error {
	return newUsageError(c, "saving asks first, which needs a terminal: use --yes to save without asking, or --stdout to print the result")
}

func newPrompter(c *cli.Command) prompter {
	return prompter{in: bufio.NewReader(c.Root().Reader), out: c.Root().ErrWriter}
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
