package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed probe
var probeFS embed.FS

var probeFiles = []string{"setup.sh", "entry.sh", "systemctl"}

// maxOutput caps what is read back from the container, which is untrusted.
const maxOutput = 512 << 20

// runtime is the container command, e.g. ["docker"] or ["sudo", "docker"].
type runtime []string

func findRuntime() (runtime, error) {
	if v := strings.Fields(os.Getenv("CURLPEEK_RUNTIME")); len(v) > 0 {
		return v, nil
	}
	for _, name := range []string{"docker", "podman"} {
		if _, err := exec.LookPath(name); err == nil {
			return runtime{name}, nil
		}
	}
	return nil, errors.New("Docker or Podman is required (or set CURLPEEK_RUNTIME, e.g. \"sudo docker\")")
}

func (r runtime) run(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, r[0], append(append([]string{}, r[1:]...), args...)...)
	var out, errb bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if len(msg) > 2000 {
			msg = "..." + msg[len(msg)-2000:]
		}
		return nil, fmt.Errorf("%s %s: %w\n%s", strings.Join(r, " "), args[0], err, msg)
	}
	return out.Bytes(), nil
}

func tarball(files map[string][]byte) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data))}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	return &buf, tw.Close()
}

// imageTag names the sandbox for a base image. The hash covers the probe, so a
// new curlpeek version gets a new tag; the prefix finds the ones it replaces.
func imageTag(base string, files map[string][]byte) (prefix, tag string) {
	h := sha256.New()
	fmt.Fprintln(h, base)
	for _, name := range probeFiles {
		h.Write(files[name])
	}
	safe := strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' {
			return c
		}
		return '-'
	}, strings.ToLower(base))
	// Different names can look the same once cleaned up, so hash the name too.
	prefix = fmt.Sprintf("%.60s-%.6x-", strings.TrimLeft(safe, ".-"), sha256.Sum256([]byte(base)))
	return prefix, fmt.Sprintf("%s%x", prefix, h.Sum(nil)[:6])
}

var legacyTag = regexp.MustCompile(`^[0-9a-f]{12}$`) // v0.1.0

// images lists the tags of all sandbox images.
func (r runtime) images(ctx context.Context) ([]string, error) {
	out, err := r.run(ctx, nil, "images", "--filter", "reference=curlpeek", "--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		return nil, err
	}
	var tags []string
	for _, l := range lines(out) {
		repo, tag, ok := strings.Cut(l, ":")
		if ok && tag != "<none>" && (repo == "curlpeek" || repo == "localhost/curlpeek") {
			tags = append(tags, tag)
		}
	}
	return tags, nil
}

func (r runtime) exists(ctx context.Context, image string) bool {
	_, err := r.run(ctx, nil, "image", "inspect", image)
	return err == nil
}

// ensureImage prepares the sandbox image. It commits a container instead of
// using "build", which would leave a build cache that "clean" cannot remove.
func (r runtime) ensureImage(ctx context.Context, base string, rebuild bool) (string, error) {
	files := map[string][]byte{}
	for _, name := range probeFiles {
		b, err := probeFS.ReadFile("probe/" + name)
		if err != nil {
			return "", err
		}
		// A checkout with CRLF line endings must still work inside Linux.
		files[name] = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	}
	prefix, tag := imageTag(base, files)
	image := "curlpeek:" + tag
	exists := r.exists(ctx, image)
	if exists && !rebuild {
		return image, nil
	}

	fmt.Fprintf(os.Stderr, "curlpeek: preparing the %s sandbox (first run only, takes up to 1 GB of disk)\n", clean(base))
	fmt.Fprintln(os.Stderr, `curlpeek: remove it any time with "curlpeek clean"`)
	hadBase := r.exists(ctx, base)
	if !hadBase || rebuild {
		if _, err := r.run(ctx, nil, "pull", base); err != nil {
			return "", err
		}
	}
	if exists {
		r.removeImage(image)
	}
	if err := r.buildImage(ctx, base, image, files); err != nil {
		return "", err
	}
	if !hadBase {
		// Only drops the name: the sandbox still uses the layers.
		r.removeImage(base)
	}
	tags, err := r.images(ctx)
	if err != nil {
		return "", err
	}
	for _, t := range tags {
		if t != tag && (strings.HasPrefix(t, prefix) || legacyTag.MatchString(t)) {
			r.removeImage("curlpeek:" + t)
		}
	}
	return image, nil
}

func (r runtime) buildImage(ctx context.Context, base, image string, files map[string][]byte) error {
	id, err := r.create(ctx, "--user", "0", "--entrypoint", "/bin/sh", base, "/setup.sh")
	if err != nil {
		return err
	}
	defer r.removeContainer(id)
	in, err := tarball(files)
	if err != nil {
		return err
	}
	if _, err := r.run(ctx, in, "cp", "-", id+":/"); err != nil {
		return err
	}
	if _, err := r.run(ctx, nil, "start", "-a", id); err != nil {
		return fmt.Errorf("could not prepare %s: %w", base, err)
	}
	_, err = r.run(ctx, nil, "commit", id, image)
	return err
}

func (r runtime) create(ctx context.Context, args ...string) (string, error) {
	out, err := r.run(ctx, nil, append([]string{"create", "--label", "curlpeek=1"}, args...)...)
	return strings.TrimSpace(string(out)), err
}

// removeContainer and removeImage use their own context to work after Ctrl-C.
func (r runtime) removeContainer(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := r.run(ctx, nil, "rm", "-f", "-v", id); err != nil {
		fmt.Fprintln(os.Stderr, "curlpeek: could not remove container", id)
	}
}

func (r runtime) removeImage(image string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := r.run(ctx, nil, "rmi", image); err != nil {
		fmt.Fprintln(os.Stderr, "curlpeek: could not remove image", image, "(still in use?)")
		return false
	}
	return true
}

// clean removes everything curlpeek left behind, except checks still running.
func (r runtime) clean(ctx context.Context) error {
	out, err := r.run(ctx, nil, "ps", "-aq", "--filter", "label=curlpeek=1", "--filter", "status=exited", "--filter", "status=created")
	if err != nil {
		return err
	}
	stale := lines(out)
	for _, id := range stale {
		r.removeContainer(id)
	}
	if out, err = r.run(ctx, nil, "ps", "-q", "--filter", "label=curlpeek=1"); err != nil {
		return err
	}
	if n := len(lines(out)); n > 0 {
		fmt.Fprintf(os.Stderr, "curlpeek: %s still running, left alone\n", plural(n, "check"))
	}
	tags, err := r.images(ctx)
	if err != nil {
		return err
	}
	removed := 0
	for _, t := range tags {
		if r.removeImage("curlpeek:" + t) {
			removed++
		}
	}
	fmt.Printf("removed %s and %s\n", plural(removed, "image"), plural(len(stale), "container"))
	return nil
}

// runProbe executes the script and returns the files the probe left in /out.
// No host path is ever mounted into the container.
func (r runtime) runProbe(ctx context.Context, image string, script []byte, shell string, args []string, limit time.Duration) (map[string][]byte, error) {
	id, err := r.create(ctx, append([]string{"--user", "0", "--memory", "4g", "--pids-limit", "4096", "--entrypoint", "/entry.sh",
		image, strconv.Itoa(int(limit.Seconds())), shell}, args...)...)
	if err != nil {
		return nil, err
	}
	defer r.removeContainer(id)

	in, err := tarball(map[string][]byte{"script": script})
	if err != nil {
		return nil, err
	}
	if _, err := r.run(ctx, in, "cp", "-", id+":/"); err != nil {
		return nil, err
	}
	// The script has root and could kill the inner timeout, so keep an outer one.
	runCtx, cancel := context.WithTimeout(ctx, limit+90*time.Second)
	defer cancel()
	if _, err := r.run(runCtx, nil, "start", id); err != nil {
		return nil, err
	}
	if _, err := r.run(runCtx, nil, "wait", id); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("interrupted")
		}
		if runCtx.Err() != nil {
			return nil, errors.New("the sandbox did not finish in time")
		}
		return nil, err
	}
	data, err := r.run(ctx, nil, "cp", id+":/out/.", "-")
	if err != nil {
		return nil, err
	}
	return untar(bytes.NewReader(data), maxOutput)
}

// untar reads regular files into memory; nothing from the container touches disk.
func untar(rd io.Reader, limit int64) (map[string][]byte, error) {
	files := map[string][]byte{}
	tr := tar.NewReader(rd)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if limit -= h.Size; limit < 0 {
			return nil, errors.New("the sandbox produced too much output")
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files[strings.TrimPrefix(strings.TrimPrefix(h.Name, "./"), "out/")] = b
	}
}
