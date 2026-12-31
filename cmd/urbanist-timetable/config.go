package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/service"
	"github.com/mjrossi/urbanist-timetable/internal/termout"
)

func configCommand() *cli.Command {
	return &cli.Command{
		Name:  "config",
		Usage: "create, change, check or explain the configuration file",
		Commands: []*cli.Command{addCommand(), showCommand(), editCommand(), removeCommand(), tidyCommand(), {
			Name:  "example",
			Usage: "print an example configuration that explains every setting",
			Action: func(_ context.Context, c *cli.Command) error {
				_, err := io.WriteString(c.Root().Writer, config.Example())
				return err
			},
		}, {
			Name:  "validate",
			Usage: "check the configuration file and build its providers and clock client",
			Action: func(_ context.Context, c *cli.Command) error {
				file, err := readConfig(c, warnOn(c))
				if err != nil {
					return err
				}
				cfg, err := file.Config(os.LookupEnv)
				if err != nil {
					return err
				}
				provs, err := newOpener(c, nil).OpenBlocks(cfg.Providers)
				if err != nil {
					return err
				}
				if cfg.Clock.URL != "" {
					if _, err := service.NewClient(cfg); err != nil {
						return err
					}
				}
				w := c.Root().Writer
				fmt.Fprintf(w, "%s: OK (%d providers, %d boards)\n", c.String("config"), len(cfg.Providers), len(cfg.Boards))
				if cfg.Clock.URL == "" && len(cfg.Boards) > 0 {
					fmt.Fprintln(w, "no clock address: boards show in `departures`; set clock.url for `clock run`")
				}
				clockOnly, sections := file.Unused()
				if len(clockOnly) > 0 {
					fmt.Fprintln(w, "no effect without a clock address: "+termout.Clean(strings.Join(clockOnly, ", ")))
				}
				if len(sections) > 0 {
					fmt.Fprintln(w, "no board uses "+termout.Clean("providers."+strings.Join(sections, ", providers.")))
				}
				writeQuotaUses(w, cfg.QuotaUses(provs))
				return nil
			},
		}},
	}
}

// loadConfig loads the whole configuration, for commands that need one. It
// tells note about a file in the old format.
func loadConfig(c *cli.Command, note func(msg string)) (*config.Config, error) {
	file, err := readConfig(c, note)
	if err != nil {
		return nil, err
	}
	return file.Config(os.LookupEnv)
}

// loadWithoutKeys is loadConfig for a query, which systems whose keys are not
// set do not stop. missing is as File.ConfigWithoutKeys gives it.
func loadWithoutKeys(c *cli.Command) (cfg *config.Config, missing map[string][]string, err error) {
	file, err := readConfig(c, warnOn(c))
	if err != nil {
		return nil, nil, err
	}
	return file.ConfigWithoutKeys(os.LookupEnv)
}

// readConfig is loadConfig without the checks and the environment.
func readConfig(c *cli.Command, note func(msg string)) (*config.File, error) {
	path := c.String("config")
	file, err := config.Read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &noConfigError{path: path, err: err}
	}
	if err != nil {
		return nil, err
	}
	if file.Old() {
		note(path + " is written for v0.11 or earlier, which the next version will no longer read: convert it with `urbanist-timetable config tidy`")
	}
	return file, nil
}

// warnOn returns a note function that prints warnings.
func warnOn(c *cli.Command) func(string) {
	return func(msg string) { warn(c.Root().ErrWriter, errors.New(msg)) }
}

// queryConfig returns the configuration path for commands that work
// without a file. A path given with --config must exist; TIMETABLE_CONFIG
// may name one that does not, as the Docker image does by default.
func queryConfig(c *cli.Command) (string, error) {
	path := c.String("config")
	if !c.IsSet("config") || os.Getenv("TIMETABLE_CONFIG") == path {
		return path, nil
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return "", &noConfigError{path: path, err: err}
	}
	return path, nil
}

// writeQuotaUses prints the estimate for each quota. Going over is a
// warning, not an error: the configuration is valid, and the estimate is
// approximate.
func writeQuotaUses(w io.Writer, uses []config.QuotaUse) {
	for _, u := range uses {
		names := "providers." + strings.Join(u.Providers, ", providers.")
		fmt.Fprintf(w, "%s: about %d requests a month, quota %d\n", names, u.Requests, u.Quota)
		if u.Over() {
			fmt.Fprintf(w, "warning: %s would exceed the monthly quota; raise refresh_interval or narrow active_hours\n", names)
		}
	}
}

func filterBoards(boards []config.Board, name string) []config.Board {
	for _, b := range boards {
		if b.Name == name {
			return []config.Board{b}
		}
	}
	return nil
}
