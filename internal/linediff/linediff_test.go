package linediff_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/mjrossi/urbanist-timetable/internal/linediff"
)

func TestLines(t *testing.T) {
	tests := map[string]struct{ a, b, want string }{
		"same":              {"a\nb\n", "a\nb\n", ""},
		"from nothing":      {"", "a\n", "+ a\n"},
		"to nothing":        {"a\n", "", "- a\n"},
		"changed":           {"1\n2\n3\nold\n5\n6\n7\n", "1\n2\n3\nnew\n5\n6\n7\n", "  2\n  3\n- old\n+ new\n  5\n  6\n"},
		"far apart":         {"x\n1\n2\n3\n4\n5\nx\n", "y\n1\n2\n3\n4\n5\ny\n", "- x\n+ y\n  1\n  2\n  ...\n  4\n  5\n- x\n+ y\n"},
		"close together":    {"x\n1\n2\n3\n4\nx\n", "y\n1\n2\n3\n4\ny\n", "- x\n+ y\n  1\n  2\n  3\n  4\n- x\n+ y\n"},
		"moved":             {"a\nb\nc\n", "b\nc\na\n", "- a\n  b\n  c\n+ a\n"},
		"no final newline":  {"a", "a\nb", "  a\n+ b\n"},
		"a whole paragraph": {"[b]\n1\n\n[b]\n2\n\n[b]\n3\n", "[b]\n1\n\n[b]\n3\n", "  1\n\n- [b]\n- 2\n-\n  [b]\n  3\n"},
		"a new paragraph":   {"[b]\n1\n\n[b]\n3\n", "[b]\n1\n\n[b]\n2\n\n[b]\n3\n", "  1\n\n+ [b]\n+ 2\n+\n  [b]\n  3\n"},
		"line endings":      {"a\r\nb\r\n", "a\r\nc\r\n", "  a\n- b\n+ c\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, linediff.Lines(tt.a, tt.b)); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}
