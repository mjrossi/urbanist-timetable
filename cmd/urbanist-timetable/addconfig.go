package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/atomicfile"
	"github.com/mjrossi/urbanist-timetable/internal/config"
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
	if err := checkConfig(string(old)); err != nil {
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
	src, added, err := appendBoard(old, existing, a)
	if err != nil {
		return err
	}

	// A block already in the file is taken to be set up.
	var missing []string
	if added != "" {
		missing = missingVars(a.system)
	}
	if c.Bool("stdout") {
		if _, err := io.WriteString(c.Root().Writer, src); err != nil {
			return err
		}
		if len(missing) > 0 {
			printKeyHint(c.Root().ErrWriter, a.system, missing, "")
		}
		return nil
	}
	if err := replaceFile(path, []byte(src)); err != nil {
		return fmt.Errorf("config add: %w", err)
	}
	w := c.Root().Writer
	fmt.Fprintf(w, "Added board %s to %s", a.board, path)
	if added != "" {
		fmt.Fprintf(w, ", with [providers.%s]", added)
	}
	fmt.Fprintln(w, ".")
	printTry(w, a.system, missing, "urbanist-timetable departures "+a.board)
	return nil
}

// appendBoard adds a's board to the end of old, after a [providers] block
// for its system when existing has none. It appends text rather than
// encoding the configuration again, which would drop the file's comments.
// added names the block it added, if any.
func appendBoard(old []byte, existing *config.File, a boardAnswers) (src, added string, err error) {
	name, found := findBlock(existing.Blocks(), a.block.Settings())
	if !found {
		name = unused(a.system.BlockName(), slices.Collect(maps.Keys(existing.Blocks())))
	}

	b := append([]byte(nil), old...)
	if len(b) > 0 && b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	b = append(b, '\n')
	if !found {
		section, err := systemSection(a.system, a.block, name)
		if err != nil {
			return "", "", err
		}
		b = append(b, section...)
		b = append(b, '\n')
		added = name
	}
	b = append(b, boardSection(a, name)...)

	src = string(b)
	if err := checkConfig(src); err != nil {
		return "", "", fmt.Errorf("config add would make an invalid file: %w", err)
	}
	return src, added, nil
}

// findBlock names a block that reads the same system as settings: by the
// key that says which system a generated block reads. Blocks written by
// hand in another way are not found, and get a block of their own.
func findBlock(blocks map[string]map[string]any, settings map[string]any) (string, bool) {
	for _, name := range slices.Sorted(maps.Keys(blocks)) {
		if sameSystem(blocks[name], settings) {
			return name, true
		}
	}
	return "", false
}

func sameSystem(a, b map[string]any) bool {
	if a["type"] != b["type"] {
		return false
	}
	for _, k := range []string{"system", "static_url", "feed"} {
		if v, ok := b[k].(string); ok && v != "" {
			return a[k] == v
		}
	}
	return false
}

// replaceFile writes b to the file at path, following a symbolic link and
// keeping the file's permissions.
func replaceFile(path string, b []byte) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	fi, err := os.Stat(target)
	if err != nil {
		return err
	}
	return atomicfile.Write(target, b, fi.Mode().Perm())
}
