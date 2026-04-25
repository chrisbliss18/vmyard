package ui

import (
	"fmt"
	"io"
	"os"

	"github.com/charmbracelet/lipgloss"
)

var (
	headingStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	infoStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("12"))
	successStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Bold(true)
	warnStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("11")).Bold(true)
	errorStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Bold(true)
	keyStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("13"))
	dimStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

func Heading(s string) {
	fmt.Fprintln(os.Stdout, headingStyle.Render(s))
}

func Info(format string, args ...any) {
	fmt.Fprintln(os.Stdout, infoStyle.Render("==> ")+fmt.Sprintf(format, args...))
}

func Success(format string, args ...any) {
	fmt.Fprintln(os.Stdout, successStyle.Render("✓ ")+fmt.Sprintf(format, args...))
}

func Warn(format string, args ...any) {
	fmt.Fprintln(os.Stderr, warnStyle.Render("! ")+fmt.Sprintf(format, args...))
}

func Error(format string, args ...any) {
	fmt.Fprintln(os.Stderr, errorStyle.Render("✗ ")+fmt.Sprintf(format, args...))
}

func Dim(s string) string { return dimStyle.Render(s) }

func KV(w io.Writer, key, value string) {
	fmt.Fprintf(w, "  %s %s\n", keyStyle.Render(fmt.Sprintf("%-18s", key+":")), value)
}

func PrintKV(key, value string) { KV(os.Stdout, key, value) }
