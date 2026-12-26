package main

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/dustin/go-humanize"
	"github.com/fatih/color"
	"github.com/mattn/go-runewidth"
)

type activity struct {
	stage, progress, status bool
	label, detail, unit     string
	current, total          int64
}

func readActivity(record slog.Record, attrs []slog.Attr) activity {
	a := activity{label: record.Message}
	read := func(attr slog.Attr) bool {
		switch attr.Key {
		case "stage":
			a.stage = attr.Value.Kind() == slog.KindBool && attr.Value.Bool()
		case "progress":
			a.progress = attr.Value.Kind() == slog.KindBool && attr.Value.Bool()
		case "stage_result":
			a.status = attr.Value.Kind() == slog.KindBool && attr.Value.Bool()
		case "current":
			a.current = activityCount(attr.Value)
		case "total":
			a.total = activityCount(attr.Value)
		case "unit":
			a.unit = attr.Value.String()
		case "detail":
			a.detail = attr.Value.String()
		}
		return true
	}
	for _, attr := range attrs {
		read(attr)
	}
	record.Attrs(read)
	return a
}

func activityCount(value slog.Value) int64 {
	if value.Kind() == slog.KindInt64 {
		return value.Int64()
	}
	return 0
}

const progressDelay = 250 * time.Millisecond

type progressLine struct {
	activity

	started   time.Time
	announced time.Time
}

type progressState struct {
	style textStyle
	rows  []progressLine
}

func (p *progressState) update(a activity) {
	switch {
	case a.stage:
		p.rows = append(p.rows, progressLine{activity: a, started: time.Now()})
	case a.progress, a.status:
		index := slices.IndexFunc(p.rows, func(row progressLine) bool { return row.label == a.label })
		if index < 0 {
			return
		}
		if a.status {
			p.rows = slices.Delete(p.rows, index, index+1)
		} else {
			p.rows[index].current, p.rows[index].total, p.rows[index].unit = a.current, a.total, a.unit
		}
	}
}

func (p *progressState) view(now time.Time, width, height int) string {
	var lines []string
	budget := min(6, max(0, height-1))
	frame := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}[(now.UnixMilli()/100)%10]
	for _, row := range p.rows {
		if now.Sub(row.started) < progressDelay {
			continue
		}
		if len(lines) == budget {
			break
		}
		lines = append(lines, progressText(p.style, &row, width, now, frame))
	}
	return strings.Join(lines, "\n")
}

func (p *progressState) plain(now time.Time) string {
	if len(p.rows) == 0 {
		return ""
	}
	row := &p.rows[len(p.rows)-1]
	if now.Sub(row.started) < 2*time.Second || !row.announced.IsZero() && now.Sub(row.announced) < 30*time.Second {
		return ""
	}
	line := cleanLine(row.label)

	if row.detail != "" {
		line += ": " + cleanLine(row.detail)
	}
	if row.total > 0 {
		line += fmt.Sprintf(" (%d / %d %s)", row.current, row.total, cleanLine(row.unit))
	}
	row.announced = now
	return fmt.Sprintf("%s (%s)\n", line, now.Sub(row.started).Round(time.Second))
}

const barWidth = 20

// segment is rendered text with the plain text that sets its width.
type segment struct{ plain, painted string }

func progressText(style textStyle, line *progressLine, width int, now time.Time, frame string) string {
	mark := frame
	if line.total > 0 {
		mark = ""
	}
	const indent = ""
	attribute := color.Faint
	faint := func(text string) segment { return segment{text, style.paint(text, color.Faint)} }
	var bar, counts segment
	if line.unit != "" {
		counts = faint(amount(line.current, line.unit))
		if line.total > 0 {
			counts = faint(amounts(line.current, line.total, line.unit))
			filled := int(min(barWidth, max(0, barWidth*line.current/line.total)))
			done, left := strings.Repeat("━", filled), strings.Repeat("─", barWidth-filled)
			bar = segment{done + left, style.paint(done, color.Bold) + style.paint(left, color.Faint)}
		}
	}
	var elapsed segment
	if duration := now.Sub(line.started).Round(time.Second); duration > 0 {
		elapsed = faint("(" + duration.String() + ")")
	}
	label, detail := cleanLine(line.label), cleanLine(line.detail)
	available := max(0, width-runewidth.StringWidth(indent+mark)-2)
	measure := func(parts ...segment) int {
		total := 0
		for i, part := range parts {
			if part.plain != "" {
				separator := 1
				if i == 0 {
					separator = 2
				}
				total += separator + runewidth.StringWidth(part.plain)
			}
		}
		return total
	}
	// Drop the bar, then shorten the detail, then drop the counts and the
	// time; the label is shortened last.
	room := available - runewidth.StringWidth(label)
	if measure(faint(detail), bar, counts, elapsed) > room {
		bar = segment{}
	}
	if over := measure(faint(detail), counts, elapsed) - room; over > 0 && detail != "" {
		detail = runewidth.Truncate(detail, max(0, runewidth.StringWidth(detail)-over), "…")
		if runewidth.StringWidth(detail) < 8 {
			detail = ""
		}
	}
	if measure(faint(detail), counts, elapsed) > room {
		counts = segment{}
	}
	if measure(faint(detail), elapsed) > room {
		elapsed = segment{}
	}
	parts := []segment{faint(detail), bar, counts, elapsed}
	tail := "…"
	if available-measure(parts...) < runewidth.StringWidth(tail) {
		tail = ""
	}
	var text strings.Builder
	text.WriteString(indent)
	if mark != "" {
		text.WriteString(style.paint(mark, attribute) + " ")
	}
	text.WriteString(style.paint(runewidth.Truncate(label, max(0, available-measure(parts...)), tail), color.Bold, color.FgHiMagenta))
	for i, part := range parts {
		if part.plain != "" {
			separator := " "
			if i == 0 {
				separator = ": "
			}
			text.WriteString(separator + part.painted)
		}
	}
	return text.String()
}

// amount formats a transfer count in its unit.
func amount(count int64, unit string) string {
	if unit == "bytes" {
		return humanize.IBytes(uint64(max(0, count)))
	}
	return humanize.Comma(count) + " " + unit
}

// amounts formats progress toward a known total.
func amounts(current, total int64, unit string) string {
	if unit == "bytes" {
		return amount(current, unit) + " / " + amount(total, unit)
	}
	return humanize.Comma(current) + " / " + amount(total, unit)
}

func cleanLine(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}
