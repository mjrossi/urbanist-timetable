package display_test

import (
	"testing"

	"github.com/mjrossi/urbanist-timetable/internal/display"
)

func TestCleanRemovesControlAndFormatCharacters(t *testing.T) {
	if got := display.Clean("a\x1b]0;x\x07b\u202ec\u009bd\ne"); got != "a]0;xbcde" {
		t.Errorf("Clean = %q", got)
	}
}
