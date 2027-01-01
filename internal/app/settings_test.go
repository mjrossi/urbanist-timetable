package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/config"
)

func TestParseSetting(t *testing.T) {
	tests := []struct{ key, answer, want, wantErr string }{
		{"clock.password", "CLOCK_PASSWORD", `"${CLOCK_PASSWORD}"`, ""},
		{"clock.password", "${CLOCK_PASSWORD}", `"${CLOCK_PASSWORD}"`, ""},
		{"clock.password", "hunter2", "", "name of the variable"},
		{"clock.url", "http://192.168.1.50", `"http://192.168.1.50"`, ""},
		{"clock.url", "http://${CLOCK_HOST}", `"http://${CLOCK_HOST}"`, ""},
		{"clock.url", "ftp://192.168.1.50", "", "url"},
		{"per_row", "2", "2", ""},
		{"per_row", "two", "", "whole number"},
	}
	all := config.Settings()
	for _, tt := range tests {
		s := all[slices.IndexFunc(all, func(s config.Setting) bool { return s.Key == tt.key })]
		got, err := ParseSetting(s, tt.answer)
		if got != tt.want || (err != nil) != (tt.wantErr != "") {
			t.Errorf("%s = %q: got %q, %v; want %q", tt.key, tt.answer, got, err, tt.want)
		}
		if err != nil && (!strings.Contains(err.Error(), tt.wantErr) || strings.Contains(err.Error(), "hunter2")) {
			t.Errorf("%s = %q: err = %v", tt.key, tt.answer, err)
		}
	}
}
