package main

import (
	"bytes"
	"cmp"
	"context"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func rec(kind, mode, size, mtime, p string) string {
	return strings.Join([]string{kind, mode, size, mtime, "0", p}, "\t") + "\x00"
}

func sample() map[string][]byte {
	base := rec("f", "644", "10", "1", "/etc/hosts") + rec("f", "644", "5", "1", "/etc/gone") + rec("f", "644", "5", "1", "/etc/same")
	return map[string][]byte{
		"rc": []byte("0\n"), "secs": []byte("3\n"), "upstream": []byte("8.8.8.8\n"),
		"pre": []byte(base),
		"post": []byte(rec("f", "644", "11", "2", "/etc/hosts") + rec("f", "644", "5", "1", "/etc/same") +
			rec("f", "755", "100", "2", "/home/dev/.foo/a") + rec("f", "755", "50", "2", "/home/dev/.foo/b/c") +
			rec("f", "4755", "7", "2", "/usr/local/bin/s") + rec("f", "644", "9", "2", "/usr/lib/pkg.so") +
			rec("f", "644", "1", "2", "/etc/systemd/system/x.service") +
			rec("l", "777", "1", "2", "/etc/systemd/system/multi-user.target.wants/x.service") +
			rec("f", "644", "1", "2", "/tmp/tmp.1") + rec("f", "644", "1", "2", "/etc/cron.d/x")),
		"pkgs.before": []byte("a\n"), "pkgs.after": []byte("a\nb\n"), "pkgfiles": []byte("/lib/pkg.so\n"),
		"before/%home%dev%.bashrc": []byte("x\n"), "after/%home%dev%.bashrc": []byte("x\ny\n"),
		"sudo.log": []byte("Dec 1 : dev : PWD=/ ; USER=root ; COMMAND=/usr/bin/cp a b\n"),
		"dns.log":  []byte("dnsmasq[1]: query[A] Foo.io from 127.0.0.1\ndnsmasq[1]: query[SRV] _http._tcp.foo.io from 127.0.0.1\ndnsmasq[1]: reply foo.io is 1.2.3.4\n"),
		"conns":    []byte("04030201:01BB\n01010101:0050\n0100007F:0035\n08080808:0035\n"),
	}
}

func TestBuildReport(t *testing.T) {
	r, err := buildReport(sample())
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	check("changed", r.Changed, []string{"/etc/hosts"})
	check("removed", r.Removed, []string{"/etc/gone"})
	check("packages", r.Packages, []string{"b"})
	check("package files", r.PackageFiles, 1)
	check("setuid", r.Setuid, []string{"/usr/local/bin/s"})
	check("services", r.Services, []Service{{"x.service", true}})
	check("sensitive", r.Sensitive, []string{"/etc/cron.d/x"})
	check("temp", r.TempLeft, []string{"/tmp/tmp.1"})
	check("hosts", r.Hosts, []string{"foo.io"})
	check("direct", r.DirectIPs, []string{"1.1.1.1:80"})
	check("sudo", r.Sudo, []string{"/usr/bin/cp a b"})
	check("edits", r.Edits, []Edit{{Path: "/home/dev/.bashrc", Added: []string{"y"}}})
	if !slices.Contains(r.Added, Group{"/home/dev/.foo/", 2, 150}) {
		t.Errorf("added = %v", r.Added)
	}
}

func TestBuildReportIncomplete(t *testing.T) {
	in := sample()
	delete(in, "post")
	if _, err := buildReport(in); err == nil {
		t.Error("expected an error for a missing manifest")
	}
}

func TestSplitArgs(t *testing.T) {
	own, script := splitArgs([]string{"--json", "u", "--", "-y", "--"})
	if !reflect.DeepEqual(own, []string{"--json", "u"}) || !reflect.DeepEqual(script, []string{"-y", "--"}) {
		t.Errorf("got %v %v", own, script)
	}
}

func TestDetectShell(t *testing.T) {
	for in, want := range map[string]string{"#!/bin/sh\n": "sh", "#!/usr/bin/env bash\n": "bash", "echo bash": "sh", "": "sh"} {
		if got := detectShell([]byte(in)); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

func TestParseHexAddr(t *testing.T) {
	if ip, port := parseHexAddr("0101A8C0:01BB"); ip.String() != "192.168.1.1" || port != 443 {
		t.Errorf("got %v %d", ip, port)
	}
	if ip, _ := parseHexAddr("0000000000000000FFFF00000100007F:01BB"); !ip.IsLoopback() {
		t.Errorf("mapped loopback: got %v", ip)
	}
	if ip, _ := parseHexAddr("junk"); ip != nil {
		t.Error("junk should not parse")
	}
}

func TestRenderIsSafeForTerminals(t *testing.T) {
	r := &Report{Hosts: []string{"a\x1b]0;x\x07b"}, Sudo: []string{"x\u202ey\nz\u009b"}}
	var b bytes.Buffer
	render(&b, r, false)
	if strings.ContainsAny(b.String(), "\x1b\x07\u202e\u009b") {
		t.Errorf("unsafe output: %q", b.String())
	}
}

func TestDiff(t *testing.T) {
	a := &Report{Hosts: []string{"a.io"}, Sudo: []string{"mv /tmp/tmp.AAA /usr/bin/x"}, BytesAdded: 1}
	b := &Report{Hosts: []string{"a.io", "evil.io"}, Sudo: []string{"mv /tmp/tmp.BBB /usr/bin/x"}, BytesAdded: 2}
	if got := diffReports(a, b); !reflect.DeepEqual(got, []string{"+ host: evil.io"}) {
		t.Errorf("got %v", got)
	}
}

func TestCanonical(t *testing.T) {
	for in, want := range map[string]string{"/lib/a": "/usr/lib/a", "/sbin/a": "/usr/bin/a", "/usr/lib64/a": "/usr/lib/a", "/etc/a": "/etc/a"} {
		if got := canonical(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestImageTag(t *testing.T) {
	old := map[string][]byte{"entry.sh": []byte("1")}
	p1, t1 := imageTag("ubuntu:24.04", old)
	p2, t2 := imageTag("ubuntu:24.04", map[string][]byte{"entry.sh": []byte("2")})
	if p1 != p2 || t1 == t2 {
		t.Errorf("a new probe must keep the prefix and change the tag: %s %s", t1, t2)
	}
	if p, _ := imageTag("ubuntu-24.04", old); p == p1 {
		t.Error("different images must not share a prefix")
	}
	if _, tag := imageTag("Reg.io:5000/x/"+strings.Repeat("y", 200)+"@sha256:ab", old); len(tag) > 128 || strings.ContainsAny(tag, ":/@") {
		t.Errorf("bad tag %q", tag)
	}
}

func TestEndToEnd(t *testing.T) {
	if os.Getenv("CURLPEEK_E2E") == "" {
		t.Skip("set CURLPEEK_E2E=1 to run against a real container runtime")
	}
	name := cmp.Or(os.Getenv("CURLPEEK_E2E_OS"), "ubuntu")
	base := cmp.Or(systems[name], name)
	script, err := os.ReadFile("testdata/kitchen-sink.sh")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := findRuntime()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	image, err := rt.ensureImage(ctx, base, false)
	if err != nil {
		t.Fatal(err)
	}
	out, err := rt.runProbe(ctx, image, script, "bash", []string{"--two words"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	r, err := buildReport(out)
	if err != nil {
		t.Fatal(err)
	}
	has := func(name string, l []string, want string) {
		t.Helper()
		if !slices.ContainsFunc(l, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("%s %q lacks %q", name, l, want)
		}
	}
	if r.ExitCode != 0 {
		t.Errorf("exit %d: %s", r.ExitCode, r.LogTail)
	}
	has("setuid", r.Setuid, "demo-suid")
	has("sensitive", r.Sensitive, "/etc/cron.d/demo")
	has("removed", r.Removed, "/etc/shells")
	has("hosts", r.Hosts, "example.com")
	has("direct", r.DirectIPs, "1.1.1.1:80")
	has("sudo", r.Sudo, "demo-user")
	has("temp", r.TempLeft, "/tmp/tmp.")
	has("packages", r.Packages, "tree")
	for _, g := range r.Added {
		if strings.HasSuffix(g.Path, "/tree") {
			t.Errorf("package file counted as the script's own: %v", g)
		}
	}
	service := "demo.service"
	if name == "alpine" {
		service = "demo"
	}
	if !slices.Contains(r.Services, Service{service, true}) {
		t.Errorf("services = %v", r.Services)
	}
	var e []string
	for _, x := range r.Edits {
		e = append(e, x.Added...)
	}
	has("edits", e, "export DEMO=1")
	has("edits", e, "demo-user")

	// A script that never ends must be stopped and reported as such.
	out, err = rt.runProbe(ctx, image, []byte("sleep 600"), "sh", nil, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if r, err = buildReport(out); err != nil || !r.TimedOut {
		t.Errorf("timeout not reported: %v %+v", err, r)
	}
}
