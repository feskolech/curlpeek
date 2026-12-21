package main

import (
	"fmt"
	"io"
	"strings"
	"unicode"
)

// clean makes container-controlled text safe to print: no control characters,
// escape sequences or invisible direction overrides.
func clean(s string) string {
	return strings.Map(func(c rune) rune {
		if c == '\n' || c == '\t' {
			return c
		}
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == unicode.ReplacementChar {
			return '?'
		}
		return c
	}, s)
}

func oneLine(s string, max int) string {
	s = strings.NewReplacer("\n", " ", "\t", " ").Replace(clean(s))
	if r := []rune(s); len(r) > max {
		return string(r[:max-3]) + "..."
	}
	return s
}

func tilde(p string) string {
	if p == home || strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

func size(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.0f KB", float64(n)/1e3)
	}
	return fmt.Sprintf("%d B", n)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

const maxRows = 8

func render(w io.Writer, r *Report, color bool) {
	paint := func(code, s string) string {
		if !color {
			return s
		}
		return "\x1b[" + code + "m" + s + "\x1b[0m"
	}
	section := func(code, title string, rows []string) {
		if len(rows) == 0 {
			return
		}
		fmt.Fprintf(w, "\n%s\n", paint(code, title))
		for i, row := range rows {
			if i == maxRows && len(rows) > maxRows+1 {
				fmt.Fprintf(w, "  ... %d more (see --json)\n", len(rows)-i)
				break
			}
			fmt.Fprintln(w, "  "+oneLine(row, 140))
		}
	}
	paths := func(ps []string) []string {
		out := make([]string, len(ps))
		for i, p := range ps {
			out[i] = tilde(p)
		}
		return out
	}
	const bold, green, yellow, red, cyan = "1", "1;32", "1;33", "1;31", "1;36"

	fmt.Fprintf(w, "%s  (%s on %s, sha256 %.12s)\n", paint(bold, oneLine(r.Source, 120)), r.Shell, oneLine(r.Image, 80), r.SHA256)
	switch {
	case r.TimedOut:
		fmt.Fprintln(w, paint(red, fmt.Sprintf("stopped by the time limit or killed after %ds: the report is partial", r.Seconds)))
	case r.ExitCode != 0:
		fmt.Fprintln(w, paint(red, fmt.Sprintf("script failed with exit code %d after %ds: the report is partial", r.ExitCode, r.Seconds)))
	default:
		fmt.Fprintf(w, "finished in %ds\n", r.Seconds)
	}

	var rows []string
	for _, g := range r.Added {
		if g.Files == 1 {
			rows = append(rows, fmt.Sprintf("%s  %s", tilde(g.Path), size(g.Bytes)))
		} else {
			rows = append(rows, fmt.Sprintf("%s  %d files, %s", tilde(g.Path), g.Files, size(g.Bytes)))
		}
	}
	section(green, fmt.Sprintf("+ adds %s, %s", plural(r.FilesAdded, "file"), size(r.BytesAdded)), rows)

	if n := len(r.Packages); n > 0 {
		section(green, fmt.Sprintf("+ installs %s, %s", plural(n, "system package"), size(r.PackageBytes)), []string{strings.Join(r.Packages, " ")})
	}

	rows = nil
	edited := map[string]bool{}
	for _, e := range r.Edits {
		edited[e.Path] = true
		verb := ""
		if e.Created {
			verb = " (new file)"
		}
		rows = append(rows, tilde(e.Path)+verb)
		for i, l := range e.Added {
			if i == 3 && len(e.Added) > 4 {
				rows = append(rows, fmt.Sprintf("  + ... %d more lines", len(e.Added)-i))
				break
			}
			rows = append(rows, "  + "+l)
		}
		for _, l := range e.Removed {
			rows = append(rows, "  - "+l)
		}
	}
	if len(rows) > 0 {
		fmt.Fprintf(w, "\n%s\n", paint(yellow, "~ edits "+plural(len(r.Edits), "config file")))
		for _, row := range rows {
			fmt.Fprintln(w, "  "+oneLine(row, 140))
		}
	}
	rows = nil
	for _, p := range r.Changed {
		if !edited[p] {
			rows = append(rows, tilde(p))
		}
	}
	section(yellow, "~ changes "+plural(len(rows), "other existing file"), rows)
	section(red, "- removes "+plural(len(r.Removed), "file"), paths(r.Removed))

	rows = nil
	idle := 0
	for _, s := range r.Services {
		if s.Enabled {
			rows = append(rows, s.Name+"  starts at boot")
		} else {
			idle++
		}
	}
	if idle > 0 {
		rows = append(rows, plural(idle, "unit")+" installed but not enabled")
	}
	section(yellow, "* services", rows)
	section(yellow, "! sensitive locations", paths(r.Sensitive))
	section(red, "! setuid/setgid programs", paths(r.Setuid))
	section(yellow, "# runs sudo "+plural(len(r.Sudo), "time"), r.Sudo)
	section(cyan, "> contacts "+plural(len(r.Hosts), "host"), r.Hosts)
	section(red, "> connects to bare IP addresses", r.DirectIPs)
	section(yellow, "? leaves temporary files", r.TempLeft)

	if r.ExitCode != 0 {
		tail := lines([]byte(r.LogTail))
		if len(tail) > maxRows {
			tail = tail[len(tail)-maxRows:]
		}
		section(red, "last output", tail)
	}
	fmt.Fprintln(w, "\nThis is what it did in a clean container, not a guarantee of what it does on your machine.")
}
