package configedit

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/mjrossi/urbanist-timetable/internal/config"
	"github.com/mjrossi/urbanist-timetable/pkg/transit/catalog"
)

// SameMeaning compares what two files configure, however they are written:
// it returns nil, or an error naming the first difference. Sections that say
// nothing beyond a verified system's usual settings count as absent.
func SameMeaning(a, b *config.File) error {
	ma, err := meaningOf(a)
	if err != nil {
		return err
	}
	mb, err := meaningOf(b)
	if err != nil {
		return err
	}
	if len(ma.cfg.Boards) != len(mb.cfg.Boards) {
		return errors.New("the number of boards differs")
	}
	for i, board := range ma.cfg.Boards {
		if d := difference(board, mb.cfg.Boards[i]); d != "" {
			return fmt.Errorf("board %q: %s differs", board.Name, d)
		}
	}
	ma.cfg.Boards, mb.cfg.Boards = nil, nil
	if d := difference(ma.cfg, mb.cfg); d != "" {
		return fmt.Errorf("%s differs", d)
	}
	names := slices.Sorted(maps.Keys(ma.sections))
	for name := range mb.sections {
		names = append(names, name)
	}
	for _, name := range names {
		if ma.sections[name] != mb.sections[name] {
			return fmt.Errorf("section %q differs", name)
		}
	}
	return nil
}

// meaning is a loaded file whose stops name what they read, not a section.
type meaning struct {
	cfg config.Config
	// sections describes the written sections that are not redundant.
	sections map[string]string
}

// nameItself is a lookup that gives each variable a value that names it, so
// that another variable is a difference.
func nameItself(name string) (string, bool) { return "<" + name + ">", true }

func meaningOf(f *config.File) (meaning, error) {
	cfg, err := f.Config(nameItself)
	if err != nil {
		return meaning{}, err
	}
	reads := make(map[string]string, len(cfg.Providers))
	m := meaning{sections: map[string]string{}}
	for name, settings := range cfg.Providers {
		r, err := readsFrom(name, settings)
		if err != nil {
			return meaning{}, err
		}
		reads[name] = r
		if _, written := f.Blocks()[name]; written && !redundant(name, settings) {
			m.sections[name] = r
		}
	}
	for _, b := range cfg.Boards {
		for i := range b.Stops {
			s := &b.Stops[i]
			s.System = reads[s.System]
			if s.Fallback != nil {
				s.Fallback.System = reads[s.Fallback.System]
			}
		}
	}
	m.cfg = *cfg
	m.cfg.Providers = nil
	return m, nil
}

// readsFrom describes the provider a section builds. An optional key of a
// verified system that the section leaves out counts as its usual variable.
func readsFrom(name string, settings map[string]any) (string, error) {
	typ, opts, err := catalog.Resolve(name, settings)
	if err != nil {
		return "", err
	}
	id, _ := catalog.Identify(name, settings)
	if sys, ok := catalog.Get(id); ok {
		for _, k := range sys.OptionalOptions {
			if _, ok := opts[k]; !ok {
				opts[k] = "<" + sys.EnvName(k) + ">"
			}
		}
	}
	// Printing a map sorts its keys.
	return fmt.Sprintf("%s %#v", typ, map[string]any(opts)), nil
}

// redundant reports whether a section says only what the verified system it
// reads means without one. settings are as meaningOf loads them.
func redundant(name string, settings map[string]any) bool {
	id, _ := catalog.Identify(name, settings)
	sys, ok := catalog.Get(id)
	if !ok {
		return false
	}
	usual := map[string]any{"system": id}
	for _, k := range sys.EnvOptions() {
		usual[k] = "<" + sys.EnvName(k) + ">"
	}
	a, err := readsFrom(name, settings)
	b, usualErr := readsFrom(id, usual)
	return err == nil && usualErr == nil && a == b
}

// difference is the key of the first setting that a and b, two structs of
// the same type, disagree on, or "".
func difference(a, b any) string {
	return differs(reflect.ValueOf(a), reflect.ValueOf(b))
}

func differs(a, b reflect.Value) string {
	for i := range a.NumField() {
		field := a.Type().Field(i)
		if !field.IsExported() {
			continue
		}
		key, _, _ := strings.Cut(field.Tag.Get("toml"), ",")
		if inner, ok := differsWithin(a.Field(i), b.Field(i)); ok {
			return strings.Trim(key+"."+inner, ".")
		}
	}
	return ""
}

// differsWithin compares two values of one setting. inner is the key of the
// difference inside them, if they are tables or lists of tables.
func differsWithin(a, b reflect.Value) (inner string, differ bool) {
	switch {
	case a.Kind() == reflect.Pointer && !a.IsNil() && !b.IsNil():
		return differsWithin(a.Elem(), b.Elem())
	case a.Kind() == reflect.Struct:
		inner = differs(a, b)
		return inner, inner != ""
	case a.Kind() == reflect.Slice && a.Type().Elem().Kind() == reflect.Struct && a.Len() == b.Len():
		for i := range a.Len() {
			if inner, ok := differsWithin(a.Index(i), b.Index(i)); ok {
				return inner, true
			}
		}
		return "", false
	}
	return "", !equal(a, b)
}

func equal(a, b reflect.Value) bool {
	if k := a.Kind(); (k == reflect.Slice || k == reflect.Map) && a.Len() == 0 && b.Len() == 0 {
		return true
	}
	return reflect.DeepEqual(a.Interface(), b.Interface())
}
