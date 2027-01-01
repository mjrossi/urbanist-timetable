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
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/internal/service"
	"github.com/mjrossi/urbanist-timetable/internal/web"
)

const (
	defaultListen = "127.0.0.1:8080"
	// shutdownWait is for requests under way when the server is stopped.
	shutdownWait = 10 * time.Second
)

func serveCommand() *cli.Command {
	return &cli.Command{
		Name:  "serve",
		Usage: "show departures in a web browser, and on the clock if there is one",
		Description: "Open http://" + defaultListen + " once it runs. Without --listen, only this computer can.\n" +
			"With a clock in the configuration it also does what `clock run` does, so run one or the other.",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name: "listen", Value: defaultListen, Sources: cli.EnvVars("TIMETABLE_LISTEN"),
				Usage: "address and port to answer at; 0.0.0.0:8080 lets other devices on your network in",
			},
			&cli.StringSliceFlag{
				Name: "public-url", Sources: cli.EnvVars("TIMETABLE_PUBLIC_URL"),
				Usage: "address that a proxy serves this at, such as https://timetable.example.org",
			},
			&cli.StringFlag{
				Name: "password", Sources: cli.EnvVars("TIMETABLE_WEB_PASSWORD"),
				Usage: "ask for this password; set the variable instead, since other users of this computer can see flags",
			},
			stateFlag(),
		},
		Action: serve,
	}
}

func serve(ctx context.Context, c *cli.Command) error {
	log := newLogger(c)
	path, err := queryConfig(c)
	if err != nil {
		return err
	}
	a := newApp(c)
	file, saved, openErr := openBoards(a, path)
	if file.Old() {
		log.WarnContext(ctx, "the configuration is written for v0.11 or earlier, which the next version will no longer read: convert it with `urbanist-timetable config tidy`")
	}

	mux := http.NewServeMux()
	api := httpapi.New(httpapi.Config{App: a, File: file, Saved: saved, OpenErr: openErr, Log: log})
	mux.Handle("/api/", api)
	mux.Handle("/healthz", api)
	mux.Handle("/", web.Handler())
	password := c.String("password")
	handler, err := httpapi.Secure(mux, httpapi.Access{PublicURLs: c.StringSlice("public-url"), Password: password})
	if err != nil {
		return err
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", listenAddress(c))
	if err != nil {
		return fmt.Errorf("%w; choose another address with --listen", err)
	}
	address, open := browserAddress(listener.Addr())
	log.InfoContext(ctx, "serving", slog.String("open", address), slog.String("version", version))
	if open && password == "" {
		log.WarnContext(ctx, "anyone on your network can open this; set TIMETABLE_WEB_PASSWORD to ask for a password")
	}

	// The server's end also stops the clock.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	if openErr == nil && file.HasClock() {
		if err := startClock(ctx, &wg, file, saved, service.Options{State: c.String("state"), Version: version, Log: log}); err != nil {
			log.ErrorContext(ctx, "the clock is not started; the pages still work", slog.Any("err", err))
		}
	}
	return serveUntilDone(ctx, listener, handler, log)
}

// listenAddress is where to listen. A variable that is set but empty means
// the default: Go would listen on every interface for it.
func listenAddress(c *cli.Command) string { return cmp.Or(c.String("listen"), defaultListen) }

// openBoards opens what the file at path has. A mistake in it is for the page
// to tell, since a service that does not start cannot.
func openBoards(a *app.App, path string) (*config.File, app.Saved, error) {
	file, err := config.Read(path)
	if err != nil {
		empty, decodeErr := config.Decode(nil)
		if errors.Is(err, fs.ErrNotExist) {
			err = app.ErrNoBoards
		}
		return empty, app.Saved{}, errors.Join(err, decodeErr)
	}
	saved, err := a.OpenSaved(file)
	return file, saved, err
}

func startClock(ctx context.Context, wg *sync.WaitGroup, file *config.File, saved app.Saved, opts service.Options) error {
	cfg, err := file.Config(os.LookupEnv)
	if err != nil {
		return err
	}
	if err := cfg.RequireClock(); err != nil {
		return err
	}
	clock, err := service.NewWith(cfg, saved.Providers, opts)
	if err != nil {
		return err
	}
	wg.Go(func() {
		if err := clock.Run(ctx); err != nil && ctx.Err() == nil {
			opts.Log.ErrorContext(ctx, "the clock stopped", slog.Any("err", err))
		}
	})
	return nil
}

func serveUntilDone(ctx context.Context, l net.Listener, h http.Handler, log *slog.Logger) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(l) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownWait)
	defer cancel()
	if err := srv.Shutdown(finish); err != nil {
		log.WarnContext(ctx, "requests were cut off", slog.Any("err", err))
	}
	return ctx.Err()
}

// browserAddress is the address to open for a server at addr. open reports
// that other devices can too.
func browserAddress(addr net.Addr) (address string, open bool) {
	at, err := netip.ParseAddrPort(addr.String())
	if err != nil {
		return "http://" + addr.String(), true
	}
	ip := at.Addr().Unmap()
	open = !ip.IsLoopback()
	if ip.IsUnspecified() {
		ip = netip.AddrFrom4([4]byte{127, 0, 0, 1})
	}
	return "http://" + netip.AddrPortFrom(ip, at.Port()).String(), open
}
