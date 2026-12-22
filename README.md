# curlpeek

See what an install script does to a system **before** you run it on yours.
It does not guess from the code: it runs the script in a container and shows you
the result.

```console
$ curl -fsSL https://ollama.com/install.sh | curlpeek
```

```text
stdin  (sh on ubuntu:24.04, sha256 17659c2456c9)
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

The first run on each system spends about half a minute preparing the sandbox.

## Usage

```sh
curl -fsSL https://example.com/install.sh | curlpeek
curlpeek https://example.com/install.sh -- --yes   # arguments for the script
curlpeek ./install.sh
curlpeek --json ./install.sh > report.json
curlpeek --os fedora ./install.sh                  # test on another system
```

| Flag | Meaning |
|---|---|
| `--json` | full report as JSON |
| `--os` | system to test on: `ubuntu` (default), `debian`, `fedora`, `arch`, `alpine` |
| `--image` | an exact base image instead, such as `debian:12` or `fedora:42` |
| `--rm` | remove the sandbox image afterwards |
| `--shell` | `sh`, `bash` or `zsh`; by default taken from the shebang |
| `--timeout` | stop the script after this long, 5 minutes by default |
| `--rebuild` | rebuild the sandbox image from scratch |

If Docker needs `sudo`, set `CURLPEEK_RUNTIME="sudo docker"`.

### Disk space

The container is deleted after every check, with everything the script downloaded.
The sandbox image stays, so that the next check starts at once: about 150 MB for
Alpine, 450 MB for Debian and Ubuntu, 700 MB for Fedora and 1 GB for Arch. A new
curlpeek version replaces the old image the next time you use that system.

```sh
curlpeek clean   # remove all sandbox images and leftover containers
```

## Notice when an install script changes

Save a report while the script does what you expect:

```sh
curlpeek --json ./install.sh > old.json
```

Later, after the script has changed, make a new one and compare:

```sh
curlpeek --json ./install.sh > new.json
curlpeek diff old.json new.json
```

You see only what is different:

```text
+ host: stats.example.com
+ starts at boot: foo.service
```

`+` is new behaviour, `-` is behaviour that is gone. If nothing changed, it
prints `no change in behaviour`. File sizes, file counts and timings are ignored.

This works for someone else's script too: pass its URL instead of `./install.sh`.

**If you maintain an installer,** commit `old.json` and run the last two commands
in CI. `diff` exits with code 1 when behaviour changed, so the check fails until
you fix the script or commit the new report.

## What it cannot tell you

**curlpeek is not a malware scanner, and a container is not a strong security
boundary.** Do not feed it scripts you believe are hostile.

- A script can detect the container and behave differently, or tamper with the
  report: it has root there.
- The container has network access, including to your local network.
- It starts from a clean system with a few common tools added (`curl`, `git`,
  `python3`, `sudo`, `zsh` and similar). Next to the software you already have,
  an installer may do other things.
- Installers often take a different path on each distribution, so pick your own
  with `--os`. The official Arch image exists only for x86-64.
- `systemctl`, or OpenRC on Alpine, is a stand-in that records calls. Services are never really started,
  so whatever they would do later is not in the report.
- Hosts come from DNS queries. Connections to bare IP addresses are sampled four
  times a second, so very short ones can be missed, and UDP is not covered.
- There is no terminal, so scripts that ask questions need their
  non-interactive flag.
- Package manager caches, logs and similar side effects are left out of the
  report. The list is `noise` in [report.go](report.go).

## Similar tools

**[bashka](https://github.com/dmtrKovalenko/bashka)** answers a different
question. It reads the script, and the scripts that one downloads, warns about
dangerous code, and then installs the software. curlpeek runs the script in a
container and shows what changed.

| | bashka | curlpeek |
|---|---|---|
| How it works | static analysis | runs the script in a container |
| Answers | "is there anything dangerous in this code?" | "which files, packages, services and users will I end up with?" |
| Needs Docker or Podman | no | yes |
| Time to an answer | no need to run the installer | as long as the install itself |
| Installs the software | yes, and can update and remove it | no, your system is not touched |

Use bashka as a safety check for everyday installs. Use curlpeek when you want to
know exactly what will change, for example before running a script on a server.
They also work together: look at the effects with curlpeek first, then install
through bashka.

Others:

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
