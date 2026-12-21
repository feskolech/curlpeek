package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
)

// Random names like /tmp/tmp.Ab12 differ on every run.
var tmpRe = regexp.MustCompile(`/(?:var/)?tmp/[^\s'";]+`)

// facts flattens a report into comparable statements. Sizes, counts and
// timings are left out so that ordinary releases do not show up as changes.
func facts(r *Report) map[string]bool {
	f := map[string]bool{}
	add := func(kind string, vs ...string) {
		for _, v := range vs {
			f[kind+": "+tmpRe.ReplaceAllString(v, "/tmp/*")] = true
		}
	}
	for _, g := range r.Added {
		add("adds", tilde(g.Path))
	}
	for _, e := range r.Edits {
		for _, l := range e.Added {
			add("writes to "+tilde(e.Path), l)
		}
		for _, l := range e.Removed {
			add("deletes from "+tilde(e.Path), l)
		}
	}
	for _, s := range r.Services {
		if s.Enabled {
			add("starts at boot", s.Name)
		} else {
			add("installs unit", s.Name)
		}
	}
	add("changes", r.Changed...)
	add("removes", r.Removed...)
	add("package", r.Packages...)
	add("sensitive", r.Sensitive...)
	add("setuid", r.Setuid...)
	add("sudo", r.Sudo...)
	add("host", r.Hosts...)
	add("bare IP", r.DirectIPs...)
	add("exit code", fmt.Sprint(r.ExitCode))
	return f
}

func loadReport(name string) (*Report, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	r := &Report{}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if r.SHA256 == "" {
		return nil, fmt.Errorf("%s is not a curlpeek report", name)
	}
	return r, nil
}

func diffReports(a, b *Report) []string {
	fa, fb := facts(a), facts(b)
	var out []string
	for _, k := range sorted(fa) {
		if !fb[k] {
			out = append(out, "- "+k)
		}
	}
	for _, k := range sorted(fb) {
		if !fa[k] {
			out = append(out, "+ "+k)
		}
	}
	return out
}

// runDiff exits 1 when behaviour changed, like diff(1).
func runDiff(oldName, newName string) (int, error) {
	a, err := loadReport(oldName)
	if err != nil {
		return 2, err
	}
	b, err := loadReport(newName)
	if err != nil {
		return 2, err
	}
	if a.Image != b.Image {
		fmt.Fprintf(os.Stderr, "curlpeek: note: comparing %s with %s\n", clean(a.Image), clean(b.Image))
	}
	d := diffReports(a, b)
	if len(d) == 0 {
		fmt.Println("no change in behaviour")
		return 0, nil
	}
	for _, l := range d {
		fmt.Println(oneLine(l, 200))
	}
	return 1, nil
}
