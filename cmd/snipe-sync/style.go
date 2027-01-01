package main

import (
	"io"
	"os"

	"github.com/fatih/color"
	"golang.org/x/term"
)

// textStyle colours terminal output; other writers receive plain text.
type textStyle struct {
	enabled bool
}

func terminalOutput(out io.Writer) bool {
	if writer, ok := out.(reportWriter); ok {
		out = writer.Writer
	}
	file, ok := out.(*os.File)
	return ok && term.IsTerminal(int(file.Fd())) && os.Getenv("TERM") != "dumb"
}

func newTextStyle(out io.Writer) textStyle {
	return textStyle{enabled: terminalOutput(out) && os.Getenv("NO_COLOR") == "" && os.Getenv("CI") == ""}
}

func (s textStyle) paint(text string, attributes ...color.Attribute) string {
	if !s.enabled || text == "" {
		return text
	}
	style := color.New(attributes...)
	style.EnableColor()
	return style.Sprint(text)
}

func (s textStyle) label(name string) string {
	return s.paint(name+":", color.FgCyan)
}

func (s textStyle) change(before, after string) string {
	return s.paint(before, color.Faint) + " → " + after
}

func (s textStyle) heading(subject, status string) string {
	return s.marker(status) + " " + s.paint(subject+":", color.Bold)
}

func (s textStyle) marker(status string) string {
	switch status {
	case "applied", "complete":
		return s.paint("✓", color.FgHiGreen)
	case "failed", "partial":
		return s.paint("✗", color.FgHiRed)
	case "warning":
		return s.paint("!", color.FgHiYellow)
	case "planned":
		return s.paint("→", color.FgHiYellow)
	case "blocked", "not_attempted":
		return s.paint("–", color.FgHiYellow)
	default:
		return s.paint("–", color.Faint)
	}
}
