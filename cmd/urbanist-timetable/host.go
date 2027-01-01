package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/accounts"
	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/directory"
	"github.com/mjrossi/urbanist-timetable/internal/hosting"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/internal/web"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/providers"
)

// bodyWait is how long a visitor may take to send a request, which is small.
const bodyWait = 30 * time.Second

func hostCommand() *cli.Command {
	return &cli.Command{
		Name:  "host",
		Usage: "run a site where people you invite keep their own boards",
		Description: "It needs the address that the site has, with HTTPS, and the systems to offer.\n" +
			"Once it runs, `host invite NAME` makes a link for someone. Each agency's key comes from\n" +
			"the environment, and everyone uses the same one.",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name: "public-url", Sources: cli.EnvVars("TIMETABLE_PUBLIC_URL"),
				Usage: "the site's only address, such as https://timetable.example.org",
			},
			&cli.StringSliceFlag{
				Name: "system", Sources: cli.EnvVars("TIMETABLE_SYSTEMS"),
				Usage: "a verified system to offer; give it again for more, or a list with commas",
			},
			&cli.StringFlag{
				Name: "database", Value: filepath.Join(filepath.Dir(config.DefaultPath()), "accounts.db"), Sources: cli.EnvVars("TIMETABLE_DATABASE"),
				Usage: "the file with the accounts and their boards",
			},
			&cli.StringFlag{
				Name: "listen", Value: defaultListen, Sources: cli.EnvVars("TIMETABLE_LISTEN"),
				Usage: "address and port to answer at",
			},
			&cli.StringFlag{
				Name: "client-address", Sources: cli.EnvVars("TIMETABLE_CLIENT_ADDRESS"),
				Usage: "the header in which your proxy gives a visitor's address, such as Fly-Client-IP; only one that visitors cannot set themselves",
			},
		},
		Action: host,
		Commands: []*cli.Command{
			{
				Name: "invite", ArgsUsage: "NAME", Usage: "make an account and print a link to it, which works once",
				Flags: []cli.Flag{&cli.BoolFlag{
					Name: "again", Usage: "print another link to an account that exists, for someone who lost every device",
				}},
				Action: hostInvite,
			},
			{Name: "accounts", Usage: "list the accounts", Action: hostAccounts},
			{Name: "sign-out", ArgsUsage: "NAME", Usage: "sign out every device of an account, and cancel its links", Action: hostSignOut},
			{
				Name: "delete", ArgsUsage: "NAME", Usage: "delete an account and its boards",
				Flags:  []cli.Flag{&cli.BoolFlag{Name: "yes", Usage: "delete it; this cannot be undone"}},
				Action: hostDelete,
			},
			{Name: "backup", ArgsUsage: "FILE", Usage: "copy the database to a new file, also while the site runs", Action: hostBackup},
		},
	}
}

func host(ctx context.Context, c *cli.Command) error {
	if c.Args().Present() {
		return unknownSubcommand(ctx, c)
	}
	address, err := siteAddress(c)
	if err != nil {
		return err
	}
	systems := slices.DeleteFunc(c.StringSlice("system"), func(s string) bool { return s == "" })
	if len(systems) == 0 {
		return newUsageError(c, "name the systems to offer with --system or TIMETABLE_SYSTEMS, such as bart,mbta")
	}
	log := newLogger(c)
	private := hosting.PrivateLog(log)
	shared, unset, err := siteApp(systems, cacheDir(c), private)
	if err != nil {
		return fmt.Errorf("--system: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(c.String("database")), 0o700); err != nil {
		return fmt.Errorf("--database: %w", err)
	}
	store, err := accounts.Open(ctx, c.String("database"), clock)
	if err != nil {
		return fmt.Errorf("--database: %w", err)
	}
	defer func() { _ = store.Close() }()

	site, err := hosting.New(hosting.Config{
		App: shared, Store: store, PublicURL: address, Pages: web.Hosted(), Log: log, Address: visitorAddress(c.String("client-address")),
	})
	if err != nil {
		return err
	}
	defer site.Close()
	if len(unset) > 0 {
		log.WarnContext(ctx, "keys are not set, so their systems have no live times", slog.Any("vars", unset))
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", listenAddress(c))
	if err != nil {
		return fmt.Errorf("%w; choose another address with --listen", err)
	}
	at, _ := browserAddress(listener.Addr())
	log.InfoContext(ctx, "serving", slog.String("site", address), slog.String("listening", at), slog.Any("systems", systems), slog.String("version", version))
	// Not before it answers, so that a health check does not wait for the agencies.
	loading, stop := context.WithCancel(ctx)
	var loads sync.WaitGroup
	loads.Go(func() { shared.Preload(loading, systems, log) })
	defer loads.Wait()
	defer stop()
	return serveUntilDone(ctx, listener, &http.Server{Handler: site, ReadTimeout: bodyWait}, private)
}

// siteApp offers systems alone, and sees no other variables than their keys.
// unset are the keys that are missing.
func siteApp(systems []string, cache string, private *slog.Logger) (a *app.App, unset []string, err error) {
	keys, unset, err := app.SiteKeys(systems, os.LookupEnv)
	if err != nil {
		return nil, nil, err
	}
	return &app.App{
		Dir: &directory.Directory{}, Now: clock, Pool: &source.Pool{}, Env: keys,
		Options: []providers.Option{providers.WithScheduleCache(cache), providers.WithLogger(private)},
		Rules:   app.Rules{Only: systems, NoSections: true, NoClock: true},
	}, unset, nil
}

// siteAddress is --public-url, which also begins every link.
func siteAddress(c *cli.Command) (string, error) {
	raw := strings.TrimSuffix(strings.TrimSpace(c.String("public-url")), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Hostname() != "localhost" || raw != u.Scheme+"://"+u.Host || u.Hostname() == "" {
		return "", newUsageError(c, "give the site's address with --public-url or TIMETABLE_PUBLIC_URL, such as https://timetable.example.org, without a path")
	}
	return raw, nil
}

// visitorAddress reads the address of a visitor from a header that the proxy
// sets. A request without it did not come through the proxy.
func visitorAddress(header string) func(*http.Request) string {
	return func(r *http.Request) string {
		if header == "" {
			return r.RemoteAddr
		}
		return cmp.Or(r.Header.Get(header), r.RemoteAddr)
	}
}

// openSite opens the database of a site that has run. Making one here would hide
// a wrong path, and could leave it to another user than the site's.
func openSite(ctx context.Context, c *cli.Command) (*accounts.Store, error) {
	path := c.String("database")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there are no accounts at %s; run `host` once first, or name its file with --database", path)
	}
	return accounts.Open(ctx, path, clock)
}

// onAccount does something with the account that the only argument names.
func onAccount(ctx context.Context, c *cli.Command, do func(s *accounts.Store, id int64, name string) error) error {
	name, err := onlyArgument(c, "the name of an account")
	if err != nil {
		return err
	}
	store, err := openSite(ctx, c)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	id, given, err := store.Find(ctx, name)
	if errors.Is(err, accounts.ErrNoAccount) {
		return fmt.Errorf("there is no account called %q; `host accounts` lists them", name)
	}
	if err != nil {
		return err
	}
	return do(store, id, given)
}

func onlyArgument(c *cli.Command, what string) (string, error) {
	if c.Args().Len() != 1 || c.Args().First() == "" {
		return "", newUsageError(c, "give %s, in quotes if it has spaces", what)
	}
	return c.Args().First(), nil
}

func hostInvite(ctx context.Context, c *cli.Command) error {
	address, err := siteAddress(c)
	if err != nil {
		return err
	}
	show := func(name, token string) {
		fmt.Fprintf(c.Root().ErrWriter, "Send this to %s alone, since it signs in whoever opens it. It works once, until %s. "+
			"They should open it in the browser they normally use, not inside another app, since only that browser is then signed in.\n", name, clock().Add(accounts.InviteLasts).Format("2 January 15:04 MST"))
		fmt.Fprintf(c.Root().Writer, "%s/join#%s\n", address, token)
	}
	if c.Bool("again") {
		return onAccount(ctx, c, func(s *accounts.Store, id int64, name string) error {
			token, err := s.NewLink(ctx, id, accounts.InviteLasts)
			if err != nil {
				return err
			}
			show(name, token)
			return nil
		})
	}
	name, err := onlyArgument(c, "a name for the account")
	if err != nil {
		return err
	}
	store, err := openSite(ctx, c)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	token, err := store.Invite(ctx, name)
	if errors.Is(err, accounts.ErrNameTaken) {
		return fmt.Errorf("there is already an account called %q; choose another name, or use --again for another link to it", name)
	}
	if err != nil {
		return err
	}
	show(name, token)
	return nil
}

func hostAccounts(ctx context.Context, c *cli.Command) error {
	if c.Args().Present() {
		return newUsageError(c, "this takes no arguments")
	}
	store, err := openSite(ctx, c)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	all, err := store.Accounts(ctx)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		fmt.Fprintln(c.Root().Writer, "There are no accounts yet. Make one with `host invite NAME`.")
		return nil
	}
	w := tabwriter.NewWriter(c.Root().Writer, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tINVITED\tLAST SEEN")
	for _, a := range all {
		seen := "not signed in"
		if !a.LastSeen.IsZero() {
			seen = a.LastSeen.Format(time.DateOnly)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", a.Name, a.Created.Format(time.DateOnly), seen)
	}
	return w.Flush()
}

func hostSignOut(ctx context.Context, c *cli.Command) error {
	return onAccount(ctx, c, func(s *accounts.Store, id int64, name string) error {
		if err := s.SignOut(ctx, id); err != nil {
			return err
		}
		fmt.Fprintf(c.Root().Writer, "Signed out every device of %s. Its boards stay; `host invite --again` makes a new link.\n", name)
		return nil
	})
}

func hostDelete(ctx context.Context, c *cli.Command) error {
	return onAccount(ctx, c, func(s *accounts.Store, id int64, name string) error {
		if !c.Bool("yes") {
			return fmt.Errorf("this deletes the account of %s with its boards and cannot be undone; add --yes to do it", name)
		}
		if err := s.Delete(ctx, id); err != nil {
			return err
		}
		fmt.Fprintf(c.Root().Writer, "Deleted the account of %s. Backups made before still have it.\n", name)
		return nil
	})
}

func hostBackup(ctx context.Context, c *cli.Command) error {
	path, err := onlyArgument(c, "a file to write")
	if err != nil {
		return err
	}
	store, err := openSite(ctx, c)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	if err := store.Backup(ctx, path); err != nil {
		return err
	}
	fmt.Fprintf(c.Root().Writer, "Copied the accounts to %s\n", path)
	return nil
}
