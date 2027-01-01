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
	"sync"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/httpapi"
	"github.com/mjrossi/urbanist-timetable/internal/logs"
	"github.com/mjrossi/urbanist-timetable/internal/reload"
	"github.com/mjrossi/urbanist-timetable/internal/service"
	"github.com/mjrossi/urbanist-timetable/internal/source"
	"github.com/mjrossi/urbanist-timetable/internal/web"
)

const (
	defaultListen = "127.0.0.1:8080"
	// shutdownWait is for requests under way when the server is stopped.
	shutdownWait = 10 * time.Second
)

// reloadEvery is how often serve looks at the configuration file; zero is the
// watcher's own interval. Tests shorten it.
var reloadEvery time.Duration

func serveCommand() *cli.Command {
	return &cli.Command{
		Name:  "serve",
		Usage: "show departures in a web browser, and on the clock if there is one",
		Description: "Open http://" + defaultListen + " once it runs. Without --listen, only this computer can.\n" +
			"With a clock in the configuration it also does what `clock run` does, so run one or the other.\n" +
			"It follows changes to the configuration file; new environment variables need a restart.",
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
	webLog := log.With(logs.Part("web"))
	path, err := queryConfig(c)
	if err != nil {
		return err
	}
	a := newApp(c)
	a.Pool = &source.Pool{}
	// The server's end also stops the clock.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	clock := service.NewLive(ctx, service.Options{State: c.String("state"), Version: version, Log: log.With(logs.Part("clock"))})
	f := &follower{app: a, path: path, clock: clock, log: log}
	watcher, b, readErr := reload.New(path, reloadEvery)
	first := f.open(ctx, b, readErr)
	api := httpapi.New(httpapi.Config{App: a, Log: webLog, Clock: clock.State, Save: func(file app.File, text string) error {
		if err := file.Save(text); err != nil {
			return err
		}
		watcher.Look()
		return nil
	}}, first)
	// Only the newest state waits for the clock, which can take seconds to
	// answer when it is off.
	forClock := make(chan httpapi.State, 1)
	forClock <- first
	watcher.Changed = func(b []byte, err error) {
		st := f.open(ctx, b, err)
		api.Set(st)
		select {
		case <-forClock:
		default:
		}
		forClock <- st
	}

	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.Handle("/healthz", api)
	mux.Handle("/", web.Handler())
	password := c.String("password")
	handler, err := httpapi.Secure(mux, httpapi.Access{PublicURLs: c.StringSlice("public-url"), Password: password, Log: webLog})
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

	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
		clock.Wait()
	}()
	wg.Go(func() { watcher.Run(ctx) })
	wg.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case st := <-forClock:
				f.setClock(ctx, st)
			}
		}
	})
	return serveUntilDone(ctx, listener, handler, log)
}

// listenAddress is where to listen. A variable that is set but empty means
// the default: Go would listen on every interface for it.
func listenAddress(c *cli.Command) string { return cmp.Or(c.String("listen"), defaultListen) }

// follower opens the configuration each time that it changes.
type follower struct {
	app   *app.App
	path  string
	clock *service.Live
	log   *slog.Logger
	// saved is what was opened last, whose providers can be used again.
	saved app.Saved
}

// open opens the file, whose contents are b unless it could not be read. A
// mistake in it is for the page to tell, since a service that does not start
// cannot.
func (f *follower) open(ctx context.Context, b []byte, readErr error) httpapi.State {
	if errors.Is(readErr, fs.ErrNotExist) {
		f.log.InfoContext(ctx, "there is no configuration file", slog.String("path", f.path))
	}
	if readErr != nil {
		return httpapi.State{File: &config.File{}, OpenErr: fmt.Errorf("config: %w", readErr)}
	}
	file, err := config.Decode(b)
	if err != nil {
		return httpapi.State{File: file, OpenErr: err}
	}
	saved, err := f.app.OpenSaved(file, f.saved)
	if err == nil {
		f.saved = saved
	}
	return httpapi.State{File: file, Saved: saved, OpenErr: err}
}

// setClock has the clock follow st, unless its boards could not be read.
func (f *follower) setClock(ctx context.Context, st httpapi.State) {
	if st.OpenErr != nil && !errors.Is(st.OpenErr, app.ErrNoBoards) {
		return
	}
	if err := f.clock.Apply(st.File, st.Saved); err != nil && ctx.Err() == nil {
		msg := "the clock is not started; the pages still work"
		if f.clock.State().Running {
			msg = "the clock keeps the boards it had; the pages show the new ones"
		}
		f.log.ErrorContext(ctx, msg, logs.Part("clock"), logs.Err(err))
	}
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
		log.WarnContext(ctx, "requests were cut off", logs.Err(err))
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
