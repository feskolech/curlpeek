# curlpeek

See what an install script does to a system **before** you run it on yours.

```console
$ curl -fsSL https://ollama.com/install.sh | curlpeek
```

```text
stdin  (sh, sha256 17659c2456c9)
finished in 47s

+ adds 82 files, 2.8 GB
  /etc/systemd/system/  2 files, 279 B
  /usr/local/bin/ollama  47 MB
  /usr/local/lib/ollama/  76 files, 2.7 GB
  /usr/share/ollama/  3 files, 5 KB

~ edits 2 config files
  /etc/group
    + video:x:44:ubuntu,ollama
    + ollama:x:996:dev
    - video:x:44:ubuntu
  /etc/passwd
    + ollama:x:996:996::/usr/share/ollama:/bin/false

~ changes 2 other existing files
  /etc/gshadow
  /etc/shadow

* services
  ollama.service  starts at boot

# runs sudo 10 times
  /usr/bin/install -o0 -g0 -m755 -d /usr/local/bin
  /usr/bin/install -o0 -g0 -m755 -d /usr/local/lib/ollama
  /usr/bin/tar -xf - -C /usr/local
  /usr/sbin/useradd -r -s /bin/false -U -m -d /usr/share/ollama ollama
  /usr/sbin/usermod -a -G video ollama
  /usr/sbin/usermod -a -G ollama dev
  /usr/bin/tee /etc/systemd/system/ollama.service
  /usr/local/bin/systemctl daemon-reload
  ... 2 more (see --json)

> contacts 3 hosts
  github.com
  ollama.com
  release-assets.githubusercontent.com

This is what it did in a clean container, not a guarantee of what it does on your machine.
```

Replace `| sh` with `| curlpeek`. The script runs in a throwaway container, and
you get a report of new and changed files, shell profile edits, system packages,
services that start at boot, `sudo` commands, new users, cron jobs, setuid
programs, contacted hosts and forgotten temporary files.

## Install

Linux, x86-64 or ARM64, with Docker or Podman.

```sh
curl -fsSL https://raw.githubusercontent.com/feskolech/curlpeek/main/install.sh | sh
```

This puts one binary into `~/.local/bin`, checks its SHA-256, and uses no `sudo`.
Yes, it is another `curl | sh`. Once you have curlpeek, point it at its own installer.

There are also `.deb`, `.rpm` and `.apk` packages on the
[releases page](https://github.com/feskolech/curlpeek/releases), and
`go install github.com/feskolech/curlpeek@latest`.

The first run builds a sandbox image from `ubuntu:24.04`.

## Usage

```sh
curl -fsSL https://example.com/install.sh | curlpeek
curlpeek https://example.com/install.sh -- --yes   # arguments for the script
curlpeek ./install.sh
curlpeek --json ./install.sh > report.json
```

| Flag | Meaning |
|---|---|
| `--json` | full report as JSON |
| `--image` | another Debian or Ubuntu base image |
| `--shell` | `sh`, `bash` or `zsh`; by default taken from the shebang |
| `--timeout` | stop the script after this long, 5 minutes by default |
| `--rebuild` | rebuild the sandbox image from scratch |

If Docker needs `sudo`, set `CURLPEEK_RUNTIME="sudo docker"`.

## For authors of install scripts

Keep a report in your repository and let CI tell you when the installer starts
doing something new:

```sh
curlpeek --json ./install.sh > new.json
curlpeek diff install-report.json new.json   # exit code 1 if behaviour changed
```

`diff` compares behaviour: paths, services, commands, hosts, packages. It ignores
sizes, file counts and timings.

## What it cannot tell you

**curlpeek is not a malware scanner, and a container is not a strong security
boundary.** Do not feed it scripts you believe are hostile.

- A script can detect the container and behave differently, or tamper with the
  report: it has root there.
- The container has network access, including to your local network.
- It always starts from a clean Ubuntu, or another Debian-based `--image`. On
  Fedora, Arch or Alpine an installer may take a different path, and that path is
  not in the report.
- `systemctl` is a stand-in that records calls. Services are never really started,
  so whatever they would do later is not in the report.
- Hosts come from DNS queries. Connections to bare IP addresses are sampled four
  times a second, so very short ones can be missed, and UDP is not covered.
- There is no terminal, so scripts that ask questions need their
  non-interactive flag.
- Package manager caches, logs and similar side effects are left out of the
  report. The list is `noise` in [report.go](report.go).

## Similar tools

- [pcpb](https://github.com/federicotdn/pcpb) previews file changes made by a
  piped script in an Alpine container.
- [curl-pipe-bash](https://github.com/chains-project/curl-pipe-bash) derives a
  sandbox policy from the script and asks you to approve it.

## Development

```sh
go test ./...
CURLPEEK_E2E=1 go test ./...   # also runs a real container
```

## License

MIT
