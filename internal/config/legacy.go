package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"

	"github.com/pelletier/go-toml/v2"
)

// Reading the format of v0.11 and earlier is in this file. Removing the format
// also takes File.Old, configedit.ErrOldFormat and its checks, the parts of
// configedit.Tidy that rename and move settings, and the commands' messages.

// legacyConfig takes the keys of both formats, so that decoding it finds the
// real mistakes in a file of either.
type legacyConfig struct {
	Config
	Timezone   string        `toml:"timezone"`
	QuietHours DailyWindow   `toml:"quiet_hours"`
	Boards     []legacyBoard `toml:"boards"`
}

type legacyBoard struct {
	Board
	PollInterval Duration     `toml:"poll_interval"`
	ActiveHours  DailyWindow  `toml:"active_hours"`
	Timezone     string       `toml:"timezone"`
	MaxStale     Duration     `toml:"max_stale"`
	Stops        []legacyStop `toml:"stops"`
}

type legacyStop struct {
	Stop
	Provider string          `toml:"provider"`
	Fallback *legacyFallback `toml:"fallback"`
}

type legacyFallback struct {
	StopFallback
	Provider string `toml:"provider"`
}

// decodeLegacy decodes b in either format into the new one. The Config holds
// what could be decoded beside an unknown key.
func decodeLegacy(b []byte) (Config, error) {
	var old legacyConfig
	dec := toml.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	err := dec.Decode(&old)
	c, twice := old.convert()
	return c, cmp.Or(err, twice)
}

func (old legacyConfig) convert() (Config, error) {
	c := old.Config
	errs := []error{
		move(&c.Clock.Timezone, old.Timezone, "timezone", "in [clock]"),
		move(&c.Clock.QuietHours, old.QuietHours, "quiet_hours", "in [clock]"),
	}
	for i, ob := range old.Boards {
		b, err := ob.convert()
		if err != nil {
			errs = append(errs, boardError(i, b, err))
		}
		c.Boards = append(c.Boards, b)
	}
	return c, errors.Join(errs...)
}

func (old legacyBoard) convert() (Board, error) {
	const where = "in the board's clock"
	b := old.Board
	errs := []error{
		move(&b.Clock.PollInterval, old.PollInterval, "poll_interval", where),
		move(&b.Clock.ActiveHours, old.ActiveHours, "active_hours", where),
		move(&b.Clock.Timezone, old.Timezone, "timezone", where),
		move(&b.Clock.MaxStale, old.MaxStale, "max_stale", where),
	}
	for i, os := range old.Stops {
		s := os.Stop
		label := fmt.Sprintf("stops[%d]: ", i)
		errs = append(errs, renameProvider(&s.System, os.Provider, label))
		if os.Fallback != nil {
			fb := os.Fallback.StopFallback
			errs = append(errs, renameProvider(&fb.System, os.Fallback.Provider, label+"fallback: "))
			s.Fallback = &fb
		}
		b.Stops = append(b.Stops, s)
	}
	return b, errors.Join(errs...)
}

// move sets to, the new place of a setting, to its value in the old one.
func move[T comparable](to *T, old T, key, where string) error {
	var zero T
	if old != zero && *to != zero {
		return fmt.Errorf("%s: set it only %s", key, where)
	}
	*to = cmp.Or(*to, old)
	return nil
}

func renameProvider(system *string, provider, label string) error {
	if provider != "" && *system != "" {
		return errors.New(label + "set only system")
	}
	*system = cmp.Or(*system, provider)
	return nil
}
