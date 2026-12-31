package httpapi

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/app"
	"github.com/mjrossi/urbanist-timetable/internal/atomicfile"
	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/internal/configedit"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

type configBody struct {
	// Version goes in If-Match with a change.
	Version  string `json:"version"`
	Writable bool   `json:"writable"`
	// ReadOnly says why it is not writable.
	ReadOnly string            `json:"read_only,omitempty"`
	Clock    bool              `json:"clock"`
	Boards   []boardConfigBody `json:"boards"`
	// Values are the settings of the whole file that are set.
	Values   map[string]any `json:"values"`
	Settings []settingBody  `json:"settings"`
}

type boardConfigBody struct {
	Name string `json:"name"`
	// Editable is false for a board written in a way that only a person can
	// change.
	Editable bool `json:"editable"`
	// Values are those of the board, and of its stop unless Stops have theirs.
	Values map[string]any   `json:"values"`
	Stops  []stopConfigBody `json:"stops"`
	// Sections are the [providers] sections that only this board uses.
	Sections []string `json:"sections,omitempty"`
}

type stopConfigBody struct {
	System      string         `json:"system"`
	SystemTitle string         `json:"system_title"`
	Stop        string         `json:"stop"`
	Values      map[string]any `json:"values,omitzero"`
}

type settingBody struct {
	Key       string   `json:"key"`
	Scope     string   `json:"scope"`
	Kind      string   `json:"kind"`
	Help      string   `json:"help"`
	Default   any      `json:"default,omitempty"`
	Choices   []string `json:"choices,omitempty"`
	ClockOnly bool     `json:"clock_only,omitempty"`
	// Locked says why the setting cannot be changed here.
	Locked string `json:"locked,omitempty"`
}

var (
	scopes = map[config.Scope]string{config.ScopeFile: "file", config.ScopeBoard: "board", config.ScopeStop: "stop"}
	kinds  = map[config.Kind]string{
		config.KindText: "text", config.KindList: "list", config.KindYesNo: "yes/no",
		config.KindNumber: "number", config.KindDuration: "duration", config.KindLabels: "labels",
	}
)

// showConfig tells what the file has now, which can be newer than what the
// boards were opened with.
func (s *Server) showConfig(w http.ResponseWriter, r *http.Request) {
	f, err := s.config.App.ReadForChange()
	if err != nil {
		s.refuse(w, r, err)
		return
	}
	body := configBody{Version: s.versionOf(f), Clock: f.HasClock(), Boards: []boardConfigBody{}, Values: map[string]any{}}
	if s.config.Save == nil {
		body.ReadOnly = onlyShows
	} else if err := s.config.App.CanSave(); err != nil {
		s.config.Log.InfoContext(r.Context(), "the configuration cannot be changed in the browser", slog.Any("err", err))
		body.ReadOnly = notSaved(err)
	}
	body.Writable = body.ReadOnly == ""

	for _, setting := range config.Settings() {
		locked := app.Locked(f.File, setting)
		if setting.Scope == config.ScopeFile {
			if setting.Key == "clock.username" || setting.Key == "clock.password" {
				continue
			}
			if v, set := f.Value(-1, -1, setting.Key); set {
				body.Values[setting.Key] = shown(setting.Key, v)
			}
		} else if locked != "" {
			continue
		}
		body.Settings = append(body.Settings, settingBody{
			Key: setting.Key, Scope: scopes[setting.Scope], Kind: kinds[setting.Kind], Help: setting.Help,
			Default: config.Plain(setting.Default), Choices: setting.Choices, ClockOnly: setting.ClockOnly(), Locked: locked,
		})
	}
	for i, b := range f.Boards() {
		body.Boards = append(body.Boards, boardConfig(f, i, b))
	}
	w.Header().Set("ETag", body.Version)
	writeJSON(w, body)
}

func boardConfig(f app.File, i int, b config.Board) boardConfigBody {
	out := boardConfigBody{Name: b.Name, Editable: configedit.CanSet(f.Text, i, -1) == nil}
	if e, err := app.RemoveBoard(f, b.Name, false); err == nil {
		out.Sections = e.Unused
	}
	values := func(stop int, scopes ...config.Scope) map[string]any {
		v := map[string]any{}
		for _, s := range config.Settings() {
			for _, scope := range scopes {
				if s.Scope != scope || app.Locked(f.File, s) != "" {
					continue
				}
				if value, set := f.Value(i, stop, s.Key); set {
					v[s.Key] = config.Plain(value)
				}
			}
		}
		return v
	}
	stop := func(system, id string) stopConfigBody {
		return stopConfigBody{System: system, SystemTitle: titleOf(f.File, system), Stop: id}
	}
	if len(b.Stops) == 0 {
		out.Values = values(-1, config.ScopeBoard, config.ScopeStop)
		out.Stops = []stopConfigBody{stop(b.System, b.ID)}
		return out
	}
	out.Values = values(-1, config.ScopeBoard)
	for j, s := range b.Stops {
		system := s.System
		if system == "" {
			system = b.System
		}
		sb := stop(system, s.ID)
		sb.Values = values(j, config.ScopeStop)
		out.Editable = out.Editable && configedit.CanSet(f.Text, i, j) == nil
		out.Stops = append(out.Stops, sb)
	}
	return out
}

// shown is a setting of the whole file for a page, without any secret in it.
func shown(key, value string) any {
	masked := configedit.Mask(key + " = " + value + "\n")
	_, value, _ = strings.Cut(strings.TrimSpace(masked), " = ")
	return config.Plain(value)
}

// titleOf names a system as a board does: a section of file, or a verified
// system.
func titleOf(file *config.File, name string) string {
	id := name
	if settings, ok := file.Blocks()[name]; ok {
		id, _ = catalog.Identify(name, settings)
	}
	if s, ok := catalog.Get(id); ok {
		return s.Title()
	}
	return name
}

const (
	onlyShows   = "This server only shows the configuration."
	notWritable = "Urbanist Timetable cannot write to the folder of its configuration file. If that is not on purpose, the web app guide says how to change it."
)

const mountedAlone = "In Docker, the configuration file is mounted by itself, so it cannot be changed here. Mount its folder instead: the web app guide says how."

// notSaved is why the file could not be written.
func notSaved(err error) string {
	if errors.Is(err, atomicfile.ErrMounted) {
		return mountedAlone
	}
	return notWritable
}

// fileProblem is why the configuration file cannot be read or changed.
func fileProblem(err error) *problem {
	var path *fs.PathError
	switch {
	case errors.Is(err, configedit.ErrOldFormat):
		return newProblem(http.StatusConflict, "The configuration file is written for version 0.11 or earlier. Convert it with `urbanist-timetable config tidy`, then it can be changed here.")
	case errors.Is(err, configedit.ErrOneLine):
		return newProblem(http.StatusConflict, "The configuration file has its boards or stops on one line. Write each under its own [[boards]] or [[boards.stops]], then they can be changed here.")
	case errors.Is(err, app.ErrDanglingLink):
		return newProblem(http.StatusConflict, "The configuration file is a link to a file that does not exist.")
	case errors.As(err, &path):
		return newProblem(http.StatusConflict, "The configuration file cannot be read."+seeLog)
	}
	return newProblem(http.StatusConflict, "The configuration file has a mistake, so it cannot be changed here. The log says where. Fix it in the file first.")
}
