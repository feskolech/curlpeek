// Command curlpeek runs an install script in a throwaway container and
// reports what it did to the system.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"time"
)

var version = "dev"

const maxScript = 10 << 20

const usage = `curlpeek - see what an install script does before you run it

  curl -fsSL https://example.com/install.sh | curlpeek
  curlpeek https://example.com/install.sh -- --yes
  curlpeek ./install.sh
  curlpeek --os fedora ./install.sh
  curlpeek diff old.json new.json
  curlpeek clean                      remove sandbox images and leftovers

Everything after "--" is passed to the script. Needs Docker or Podman.

Flags:
`

// systems maps --os names to base images.
var systems = map[string]string{
	"ubuntu": "ubuntu:24.04",
	"debian": "debian:13-slim",
	"fedora": "fedora:latest",
	"arch":   "archlinux:latest",
	"alpine": "alpine:3",
}

func osNames() []string {
	set := map[string]bool{}
	for k := range systems {
		set[k] = true
	}
	return sorted(set)
}

// splitArgs separates curlpeek's own arguments from the script's.
func splitArgs(args []string) (own, script []string) {
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

func readLimited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxScript+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxScript {
		return nil, errors.New("script is larger than 10 MB")
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, errors.New("script is empty")
	}
	return b, nil
}

func loadScript(ctx context.Context, src string) ([]byte, error) {
	if src == "-" {
		return readLimited(os.Stdin)
	}
	if strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "http://") {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
		if err != nil {
			return nil, err
		}
		// Some sites serve HTML to anything that does not look like curl.
		req.Header.Set("User-Agent", "curl/8.5.0")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %s", src, resp.Status)
		}
		return readLimited(resp.Body)
	}
	f, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readLimited(f)
}

// detectShell picks the interpreter from the shebang, defaulting to sh.
func detectShell(script []byte) string {
	line, _, _ := strings.Cut(string(script[:min(len(script), 200)]), "\n")
	if strings.HasPrefix(line, "#!") {
		for _, s := range []string{"bash", "zsh"} {
			if strings.Contains(line, s) {
				return s
			}
		}
	}
	return "sh"
}

func run() (int, error) {
	own, scriptArgs := splitArgs(os.Args[1:])
	if len(own) > 0 && own[0] == "diff" {
		if len(own) != 3 {
			return 2, errors.New("usage: curlpeek diff old.json new.json")
		}
		return runDiff(own[1], own[2])
	}

	if len(own) > 0 && own[0] == "clean" {
		if len(own) != 1 {
			return 2, errors.New("usage: curlpeek clean")
		}
		rt, err := findRuntime()
		if err != nil {
			return 2, err
		}
		return 0, rt.clean(context.Background())
	}

	fs := flag.NewFlagSet("curlpeek", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the report as JSON")
	shell := fs.String("shell", "", "interpreter: sh, bash or zsh (default: from the shebang, else sh)")
	osName := fs.String("os", "ubuntu", "system to test on: "+strings.Join(osNames(), ", "))
	base := fs.String("image", "", "exact base image instead of --os, e.g. debian:12")
	remove := fs.Bool("rm", false, "remove the sandbox image afterwards")
	limit := fs.Duration("timeout", 5*time.Minute, "stop the script after this long")
	rebuild := fs.Bool("rebuild", false, "rebuild the sandbox image")
	showVersion := fs.Bool("version", false, "print the version")
	fs.Usage = func() { fmt.Fprint(fs.Output(), usage); fs.PrintDefaults() }
	if err := fs.Parse(own); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return 2, nil // flag already printed the problem
	}
	if *showVersion {
		fmt.Println("curlpeek", buildVersion())
		return 0, nil
	}
	if fs.NArg() > 1 {
		return 2, errors.New(`flags go before the script; script arguments go after "--"`)
	}
	switch *shell {
	case "", "sh", "bash", "zsh":
	default:
		return 2, fmt.Errorf("unsupported shell %q", *shell)
	}
	if *limit < time.Second {
		return 2, errors.New("timeout must be at least 1s")
	}
	if *base == "" {
		img, ok := systems[*osName]
		if !ok {
			return 2, fmt.Errorf("unknown system %q; use one of %s, or --image", *osName, strings.Join(osNames(), ", "))
		}
		*base = img
	}
	src := fs.Arg(0)
	if src == "" {
		if isTerminal(os.Stdin) {
			fs.Usage()
			return 2, nil
		}
		src = "-"
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	script, err := loadScript(ctx, src)
	if err != nil {
		return 2, err
	}
	if *shell == "" {
		*shell = detectShell(script)
	}
	rt, err := findRuntime()
	if err != nil {
		return 2, err
	}
	image, err := rt.ensureImage(ctx, *base, *rebuild)
	if err != nil {
		return 2, err
	}
	if *remove {
		defer rt.removeImage(image)
	}
	fmt.Fprintln(os.Stderr, "curlpeek: running the script in a throwaway container...")
	out, err := rt.runProbe(ctx, image, script, *shell, scriptArgs, *limit)
	if err != nil {
		return 2, err
	}
	rep, err := buildReport(out)
	if err != nil {
		return 2, err
	}
	rep.describe(src, script, *shell, scriptArgs, *base)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return 0, enc.Encode(rep)
	}
	render(os.Stdout, rep, isTerminal(os.Stdout) && os.Getenv("NO_COLOR") == "")
	return 0, nil
}

// buildVersion also covers "go install", which sets no linker flags.
func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && version == "dev" && strings.HasPrefix(bi.Main.Version, "v") {
		return strings.TrimPrefix(bi.Main.Version, "v")
	}
	return version
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func main() {
	code, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "curlpeek:", clean(err.Error()))
	}
	os.Exit(code)
}
