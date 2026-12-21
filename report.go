package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const home = "/home/dev"

// Report is what the script did. Lists are sorted, except Sudo and Systemctl,
// which keep the order in which things ran.
type Report struct {
	Source       string    `json:"source"`
	SHA256       string    `json:"sha256"`
	Shell        string    `json:"shell"`
	Args         []string  `json:"args,omitempty"`
	Image        string    `json:"image"`
	ExitCode     int       `json:"exit_code"`
	TimedOut     bool      `json:"timed_out,omitempty"`
	Seconds      int       `json:"seconds"`
	FilesAdded   int       `json:"files_added"`
	BytesAdded   int64     `json:"bytes_added"`
	Added        []Group   `json:"added,omitempty"`
	Changed      []string  `json:"changed,omitempty"`
	Removed      []string  `json:"removed,omitempty"`
	Edits        []Edit    `json:"edits,omitempty"`
	Packages     []string  `json:"packages,omitempty"`
	PackageFiles int       `json:"package_files,omitempty"`
	PackageBytes int64     `json:"package_bytes,omitempty"`
	Services     []Service `json:"services,omitempty"`
	Sensitive    []string  `json:"sensitive,omitempty"`
	Setuid       []string  `json:"setuid,omitempty"`
	Sudo         []string  `json:"sudo,omitempty"`
	Systemctl    []string  `json:"systemctl,omitempty"`
	Hosts        []string  `json:"hosts,omitempty"`
	DirectIPs    []string  `json:"direct_ips,omitempty"`
	TempLeft     []string  `json:"temp_left,omitempty"`
	LogTail      string    `json:"log_tail,omitempty"`
}

// Group is a set of new files under one directory, or a single file.
type Group struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

// Edit lists lines added to or removed from a watched text file.
type Edit struct {
	Path    string   `json:"path"`
	Created bool     `json:"created,omitempty"`
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

type Service struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type entry struct {
	kind, mode, mtime, uid string
	size                   int64
}

// Side effects of the package manager and logs, not of the script itself.
var noise = []string{"/tmp/", "/var/tmp/", "/run/", "/var/cache/", "/var/log/", "/var/lib/apt/", "/var/lib/dpkg/",
	"/var/lib/pam/", "/var/lib/systemd/", "/root/.cache/", "/etc/ld.so.cache", "/etc/.pwd.lock",
	"/var/lib/rpm/", "/var/lib/dnf/", "/usr/lib/sysimage/", "/var/lib/pacman/", "/etc/pacman.d/gnupg/", "/lib/apk/", "/usr/lib/apk/",
	"/etc/apk/world"}

var (
	sensitiveRe = regexp.MustCompile(`^/etc/(cron|sudoers|apt/(sources|keyrings|trusted)|yum|pki/rpm-gpg/|apk/|ssh/|sysctl|modules-load|profile\.d/|ld\.so\.(conf|preload)|xdg/autostart|pam\.d/)|/authorized_keys$|^/usr/share/keyrings/|^/var/spool/cron/|/\.config/autostart/|/\.ssh/`)
	unitRe      = regexp.MustCompile(`^(?:/etc|/usr/lib)/systemd/(?:system|user)/([^/]+\.(?:service|timer|socket))$`)
	wantsRe     = regexp.MustCompile(`/systemd/(?:system|user)/[^/]+\.(?:wants|requires)/([^/]+)$`)
	initRe      = regexp.MustCompile(`^/etc/init\.d/([^/]+)$`)
	runlevelRe  = regexp.MustCompile(`^/etc/runlevels/[^/]+/([^/]+)$`)
	queryRe     = regexp.MustCompile(`query\[[^\]]+\] (\S+) from`)
	replyRe     = regexp.MustCompile(`reply \S+ is (\S+)`)
	sudoRe      = regexp.MustCompile(`COMMAND=(.*)`)
)

func isNoise(p string) bool {
	for _, n := range noise {
		if strings.HasPrefix(p, n) {
			return true
		}
	}
	// passwd-, group- and friends are backups made by useradd.
	return strings.HasPrefix(p, "/etc/") && strings.HasSuffix(p, "-")
}

func parseManifest(b []byte) map[string]entry {
	m := map[string]entry{}
	for _, rec := range strings.Split(string(b), "\x00") {
		f := strings.SplitN(rec, "\t", 6)
		if len(f) != 6 {
			continue
		}
		size, _ := strconv.ParseInt(f[2], 10, 64)
		m[f[5]] = entry{kind: f[0], mode: f[1], size: size, mtime: f[3], uid: f[4]}
	}
	return m
}

func lines(b []byte) []string {
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimRight(l, "\r"); strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func sorted(set map[string]bool) []string {
	var out []string
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// minus returns the lines of a that are not in b, respecting repeats.
func minus(a, b []string) []string {
	n := map[string]int{}
	for _, l := range b {
		n[l]++
	}
	var out []string
	for _, l := range a {
		if n[l] > 0 {
			n[l]--
			continue
		}
		out = append(out, l)
	}
	return out
}

// canonical hides merged directories (/lib is /usr/lib, on some systems
// /usr/sbin is /usr/bin), because package lists may use either spelling.
// It is only good for comparing paths, not for showing them.
func canonical(p string) string {
	for _, d := range []string{"/bin/", "/sbin/", "/lib/", "/lib64/"} {
		if strings.HasPrefix(p, d) {
			p = "/usr" + p
			break
		}
	}
	if s, ok := strings.CutPrefix(p, "/usr/sbin/"); ok {
		return "/usr/bin/" + s
	}
	if s, ok := strings.CutPrefix(p, "/usr/lib64/"); ok {
		return "/usr/lib/" + s
	}
	return p
}

func buildReport(out map[string][]byte) (*Report, error) {
	for _, need := range []string{"pre", "post", "rc"} {
		if len(out[need]) == 0 {
			return nil, errors.New("the sandbox stopped before finishing (missing " + need + ")")
		}
	}
	r := &Report{}
	r.ExitCode, _ = strconv.Atoi(strings.TrimSpace(string(out["rc"])))
	_, late := out["timedout"]
	r.TimedOut = late || r.ExitCode == 137
	r.Seconds, _ = strconv.Atoi(strings.TrimSpace(string(out["secs"])))
	r.LogTail = string(out["logtail"])

	pre, post := parseManifest(out["pre"]), parseManifest(out["post"])
	owned := map[string]bool{}
	for _, l := range lines(out["pkgfiles"]) {
		owned[canonical(l)] = true
	}
	r.Packages = minus(lines(out["pkgs.after"]), lines(out["pkgs.before"]))

	unit, boot := unitRe, wantsRe
	if _, ok := out["openrc"]; ok {
		unit, boot = initRe, runlevelRe
	}
	units, enabled := map[string]bool{}, map[string]bool{}
	fresh := map[string]int64{}
	for p, e := range post {
		old, existed := pre[p]
		if e.kind == "d" {
			continue
		}
		if existed {
			if (old.kind != e.kind || old.mode != e.mode || old.size != e.size || old.mtime != e.mtime || old.uid != e.uid) && !isNoise(p) {
				r.Changed = append(r.Changed, p)
			}
			continue
		}
		if strings.HasPrefix(p, "/tmp/") || strings.HasPrefix(p, "/var/tmp/") {
			r.TempLeft = append(r.TempLeft, p)
		}
		if mode, _ := strconv.ParseUint(e.mode, 8, 32); e.kind == "f" && mode&0o6000 != 0 {
			r.Setuid = append(r.Setuid, p)
		}
		if isNoise(p) {
			continue
		}
		if m := unit.FindStringSubmatch(p); m != nil {
			units[m[1]] = true
		}
		if m := boot.FindStringSubmatch(p); m != nil {
			enabled[m[1]] = true
		}
		if sensitiveRe.MatchString(p) {
			r.Sensitive = append(r.Sensitive, p)
		}
		size := e.size
		if e.kind != "f" {
			size = 0
		}
		if owned[canonical(p)] {
			r.PackageFiles++
			r.PackageBytes += size
			continue
		}
		r.FilesAdded++
		r.BytesAdded += size
		fresh[p] = size
	}
	for p, e := range pre {
		if _, ok := post[p]; !ok && e.kind != "d" && !isNoise(p) {
			r.Removed = append(r.Removed, p)
		}
	}
	for _, l := range [][]string{r.Changed, r.Removed, r.TempLeft, r.Setuid, r.Sensitive} {
		sort.Strings(l)
	}
	r.Added = groupFiles(fresh)
	for u := range enabled {
		units[u] = true
	}
	for _, u := range sorted(units) {
		r.Services = append(r.Services, Service{u, enabled[u]})
	}

	r.Edits = edits(out)
	r.Systemctl = lines(out["systemctl.log"])
	for _, m := range sudoRe.FindAllStringSubmatch(string(out["sudo.log"]), -1) {
		r.Sudo = append(r.Sudo, m[1])
	}

	hosts, resolved := map[string]bool{}, map[string]bool{}
	for _, l := range lines(out["dns.log"]) {
		if m := queryRe.FindStringSubmatch(l); m != nil && strings.Contains(m[1], ".") && !strings.HasPrefix(m[1], "_") && !strings.HasSuffix(m[1], ".arpa") {
			hosts[strings.ToLower(m[1])] = true
		}
		if m := replyRe.FindStringSubmatch(l); m != nil {
			if ip := net.ParseIP(m[1]); ip != nil {
				resolved[ip.String()] = true
			}
		}
	}
	r.Hosts = sorted(hosts)
	direct := map[string]bool{}
	upstream := strings.TrimSpace(string(out["upstream"]))
	for _, l := range lines(out["conns"]) {
		ip, port := parseHexAddr(l)
		if ip == nil || port == 0 || ip.IsLoopback() || ip.IsUnspecified() || resolved[ip.String()] || ip.String() == upstream {
			continue
		}
		direct[net.JoinHostPort(ip.String(), strconv.Itoa(port))] = true
	}
	r.DirectIPs = sorted(direct)
	return r, nil
}

func edits(out map[string][]byte) []Edit {
	names := map[string]bool{}
	for k := range out {
		if d, n, ok := strings.Cut(k, "/"); ok && (d == "before" || d == "after") {
			names[n] = true
		}
	}
	var res []Edit
	for _, n := range sorted(names) {
		b, had := out["before/"+n]
		a := out["after/"+n]
		e := Edit{Path: strings.ReplaceAll(n, "%", "/"), Created: !had, Added: minus(lines(a), lines(b)), Removed: minus(lines(b), lines(a))}
		if len(e.Added)+len(e.Removed) > 0 {
			res = append(res, e)
		}
	}
	return res
}

// groupFiles collapses files by their first three path components and names
// each group after its deepest common directory.
func groupFiles(files map[string]int64) []Group {
	byTop := map[string][]string{}
	for p := range files {
		parts := strings.SplitN(p, "/", 5)
		top := strings.Join(parts[:min(len(parts), 4)], "/")
		byTop[top] = append(byTop[top], p)
	}
	var out []Group
	for _, ps := range byTop {
		g := Group{Path: ps[0], Files: len(ps)}
		if len(ps) > 1 {
			dir := path.Dir(ps[0])
			for _, p := range ps {
				for dir != "/" && !strings.HasPrefix(p, dir+"/") {
					dir = path.Dir(dir)
				}
			}
			g.Path = strings.TrimSuffix(dir, "/") + "/"
		}
		for _, p := range ps {
			g.Bytes += files[p]
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// parseHexAddr decodes an address from /proc/net/tcp or tcp6 (little-endian words).
func parseHexAddr(s string) (net.IP, int) {
	h, p, ok := strings.Cut(s, ":")
	raw, err := hex.DecodeString(h)
	if !ok || err != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil, 0
	}
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return nil, 0
	}
	return net.IP(raw), int(port)
}

func (r *Report) describe(src string, script []byte, shell string, args []string, image string) {
	if src == "-" {
		src = "stdin"
	}
	sum := sha256.Sum256(script)
	r.Source, r.SHA256, r.Shell, r.Args, r.Image = src, hex.EncodeToString(sum[:]), shell, args, image
}
