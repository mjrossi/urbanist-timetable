package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/directory"
)

// feedFlags describe a system by its feeds' addresses.
func feedFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "static", Usage: "a GTFS schedule zip, for an agency that no search finds; --system then names it"},
		&cli.StringSliceFlag{Name: "realtime", Usage: "a GTFS-Realtime TripUpdates URL, alone or with --static"},
		&cli.StringFlag{Name: "key-param", Usage: "the feed takes its key in the address, as this parameter"},
		&cli.StringFlag{Name: "key-header", Usage: "the feed takes its key in this header"},
		&cli.StringFlag{Name: "key-var", Usage: "the environment variable that holds the key"},
	}
}

// givesFeeds reports whether the flags give a feed's address.
func givesFeeds(c *cli.Command) bool { return c.IsSet("static") || c.IsSet("realtime") }

func feedsFromFlags(c *cli.Command) directory.Feeds {
	return directory.Feeds{
		Name: c.String("system"), Static: strings.TrimSpace(c.String("static")), Realtime: given(c, "realtime"),
		KeyParam: c.String("key-param"), KeyHeader: c.String("key-header"), KeyVar: c.String("key-var"),
	}
}

// isAddress reports whether an answer looks like a feed's address, even an
// incomplete one. Searching for one would send it, and any key in it, to the
// directories.
func isAddress(s string) bool {
	return strings.Contains(s, "://") || strings.ContainsAny(s, "?=") ||
		!strings.Contains(s, " ") && strings.Contains(s, "/") && strings.Contains(s, ".")
}

// askFeeds asks for a system's feeds. first is an address already given, or
// empty.
func (p prompter) askFeeds(ctx context.Context, first string) (directory.System, directory.Block, error) {
	fail := func(err error) (directory.System, directory.Block, error) {
		return directory.System{}, directory.Block{}, err
	}
	var f directory.Feeds
	if first != "" {
		isStatic, err := p.confirm(ctx, "Is this the schedule, a GTFS .zip file?")
		if err != nil {
			return fail(err)
		}
		if first, err = p.checkedAddress(ctx, first); err != nil {
			return fail(err)
		}
		if isStatic {
			f.Static = first
		} else {
			f.Realtime = []string{first}
		}
	}
	for {
		if f.Static == "" {
			var err error
			if f.Static, err = p.askAddress(ctx, "Schedule address, a GTFS .zip file, or Enter if there is none: "); err != nil {
				return fail(err)
			}
		}
		for {
			prompt := "Live times address, for GTFS-Realtime TripUpdates, or Enter if there is none: "
			if len(f.Realtime) > 0 {
				prompt = "Another live times address, or Enter to go on: "
			}
			address, err := p.askAddress(ctx, prompt)
			if err != nil {
				return fail(err)
			}
			if address == "" {
				break
			}
			f.Realtime = append(f.Realtime, address)
		}
		if f.Static != "" || len(f.Realtime) > 0 {
			break
		}
		fmt.Fprintln(p.out, "Give at least one address.")
	}
	const ref = "${"
	inStatic, inLive := strings.Contains(f.Static, ref), strings.Contains(strings.Join(f.Realtime, " "), ref)
	if !inLive && (!inStatic || len(f.Realtime) > 0) {
		question := "Does it need a key?"
		if inStatic {
			question = "Do the live times need a key too?"
		}
		if err := p.askKey(ctx, &f, question); err != nil {
			return fail(err)
		}
	}
	return p.feeds(f)
}

// askAddress asks for an address until it is a valid one or empty.
func (p prompter) askAddress(ctx context.Context, prompt string) (string, error) {
	answer, err := p.line(ctx, prompt)
	if err != nil || answer == "" {
		return "", err
	}
	return p.checkedAddress(ctx, answer)
}

// checkedAddress returns address with any key written in it moved to an
// environment variable. It asks for another when it is not valid.
func (p prompter) checkedAddress(ctx context.Context, address string) (string, error) {
	for {
		// Quotes come along from a shell command.
		address = strings.Trim(address, "'\"` ")
		err := directory.CheckAddress(address)
		if err == nil {
			return address, nil
		}
		var inURL *directory.KeyInURLError
		if errors.As(err, &inURL) {
			fmt.Fprintf(p.out, "Note: %s. The file will read it from an environment variable instead.\n", oneLine(err))
			suggested := directory.KeyVarFor(directory.NameFor(address))
			// Another secret in the same address needs its own.
			base := suggested
			for n := 2; strings.Contains(address, "${"+suggested+"}"); n++ {
				suggested = fmt.Sprintf("%s_%d", base, n)
			}
			name, err := p.askVariable(ctx, suggested)
			if err != nil {
				return "", err
			}
			address = directory.MoveKey(address, name)
			continue
		}
		fmt.Fprintf(p.out, "Not usable: %s.\n", oneLine(err))
		if address, err = p.required(ctx, "Address: "); err != nil {
			return "", err
		}
	}
}

func (p prompter) askKey(ctx context.Context, f *directory.Feeds, question string) error {
	needed, err := p.confirm(ctx, question)
	if err != nil || !needed {
		return err
	}
	for f.KeyParam == "" && f.KeyHeader == "" {
		answer, err := p.required(ctx, "Where does the key go? 1 in the address, 2 in a header: ")
		if err != nil {
			return err
		}
		switch answer {
		case "1":
			f.KeyParam, err = p.askName(ctx, "Its name in the address, such as api_key: ")
		case "2":
			f.KeyHeader, err = p.askName(ctx, "The header's name, such as X-Api-Key: ")
		default:
			fmt.Fprintln(p.out, "Give 1 or 2.")
		}
		if err != nil {
			return err
		}
	}
	address := f.Static
	if len(f.Realtime) > 0 {
		address = f.Realtime[0]
	}
	f.KeyVar, err = p.askVariable(ctx, directory.KeyVarFor(directory.NameFor(address)))
	return err
}

// askName asks for the name of a parameter or header.
func (p prompter) askName(ctx context.Context, prompt string) (string, error) {
	for {
		name, err := p.required(ctx, prompt)
		if err != nil || directory.IsParamName(name) {
			return name, err
		}
		fmt.Fprintln(p.out, "Give only the name: letters, digits, -, _ and .")
	}
}

// askVariable asks which environment variable holds a key.
func (p prompter) askVariable(ctx context.Context, suggested string) (string, error) {
	for {
		answer, err := p.line(ctx, fmt.Sprintf("Environment variable for the key [%s]: ", suggested))
		if err != nil {
			return "", err
		}
		if answer == "" {
			return suggested, nil
		}
		if directory.IsVarName(answer) {
			return answer, nil
		}
		fmt.Fprintf(p.out, "Give the variable's name, not the key: capital letters, digits and _, such as %s.\n", suggested)
	}
}
