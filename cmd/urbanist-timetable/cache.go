package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/recent"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/providers"
)

func cacheCommand() *cli.Command {
	return &cli.Command{
		Name:  "cache",
		Usage: "manage what is kept between runs: GTFS schedules, the feed list and remembered searches",
		Commands: []*cli.Command{{
			Name:  "clear",
			Usage: "delete the cached GTFS schedules, the feed list and remembered searches; the next run downloads schedules again",
			Action: func(_ context.Context, c *cli.Command) error {
				dir := cacheDir(c)
				if dir == "" {
					return newUsageError(c, "the schedule cache is off (--cache-dir off); there is nothing to clear")
				}
				n, freed, err := providers.ClearScheduleCache(dir, clock())
				listFreed, listErr := directory.ClearCache(dir)
				recentFreed, recentErr := recent.Clear(dir)
				freed += listFreed + recentFreed
				err = errors.Join(err, listErr, recentErr)
				w := c.Root().Writer
				switch {
				case n == 1:
					fmt.Fprintf(w, "removed 1 schedule (%.1f MB) from %s\n", float64(freed)/(1<<20), dir)
				case n > 1:
					fmt.Fprintf(w, "removed %d schedules (%.1f MB) from %s\n", n, float64(freed)/(1<<20), dir)
				case err == nil && listFreed+recentFreed > 0:
					fmt.Fprintf(w, "no cached schedules in %s; removed %s\n", dir, removedFiles(listFreed, recentFreed))
				case err == nil:
					fmt.Fprintf(w, "no cached schedules in %s\n", dir)
				}
				return err
			},
		}},
	}
}

// removedFiles names what `cache clear` removed besides schedules.
func removedFiles(listFreed, recentFreed int64) string {
	switch {
	case listFreed > 0 && recentFreed > 0:
		return "the feed list and remembered searches"
	case listFreed > 0:
		return "the feed list"
	default:
		return "remembered searches"
	}
}
