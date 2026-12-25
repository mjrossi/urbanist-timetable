// Package linediff compares two texts by line, for showing a change before
// it is saved.
package linediff

import "strings"

// around is how many unchanged lines are shown beside a change.
const around = 2

// Lines lists the lines that differ, "- " before those only in a and "+ "
// before those only in b, with the lines around them. A line with "..."
// stands for unchanged lines in between. It returns "" when nothing differs.
func Lines(a, b string) string {
	lines := alignParagraphs(compare(split(a), split(b)))
	show := make([]bool, len(lines))
	for i, l := range lines {
		if l.mark == ' ' {
			continue
		}
		for j := max(0, i-around); j <= min(len(lines)-1, i+around); j++ {
			show[j] = true
		}
	}
	var out strings.Builder
	last := -1
	for i, l := range lines {
		if !show[i] {
			continue
		}
		if last >= 0 && last < i-1 {
			out.WriteString("  ...\n")
		}
		last = i
		out.WriteString(strings.TrimRight(string(l.mark)+" "+l.text, " ") + "\n")
	}
	return out.String()
}

type line struct {
	mark rune
	text string
}

// compare aligns a and b on their longest common subsequence. Its table has
// a cell per pair of lines, which is fine for files written by hand.
func compare(a, b []string) []line {
	common := make([][]int, len(a)+1)
	for i := range common {
		common[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var out []line
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out = append(out, line{' ', a[i]})
			i, j = i+1, j+1
		case j == len(b) || i < len(a) && common[i+1][j] >= common[i][j+1]:
			out = append(out, line{'-', a[i]})
			i++
		default:
			out = append(out, line{'+', b[j]})
			j++
		}
	}
	return out
}

// alignParagraphs moves each run of removed or added lines up to the start of
// a paragraph, where the lines it passes are the same as its last ones.
// Otherwise the header of the next section can look like part of a change.
func alignParagraphs(lines []line) []line {
	for start := 0; start < len(lines); start++ {
		mark := lines[start].mark
		if mark == ' ' {
			continue
		}
		end := start
		for end < len(lines) && lines[end].mark == mark {
			end++
		}
		up := 0
		for up < start && lines[start-up-1].mark == ' ' && lines[start-up-1].text == lines[end-up-1].text {
			up++
			if start == up || lines[start-up-1].text == "" {
				for i := range up {
					lines[start-i-1].mark, lines[end-i-1].mark = mark, ' '
				}
				break
			}
		}
		start = end - 1
	}
	return lines
}

func split(s string) []string {
	var out []string
	for l := range strings.Lines(s) {
		out = append(out, strings.TrimRight(l, "\r\n"))
	}
	return out
}
