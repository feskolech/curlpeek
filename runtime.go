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
	"strconv"
	"strings"
	"time"
)

//go:embed probe
var probeFS embed.FS

var probeFiles = []string{"Dockerfile", "entry.sh", "systemctl"}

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
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	return &buf, tw.Close()
}

func (r runtime) ensureImage(ctx context.Context, base string, rebuild bool) (string, error) {
	h := sha256.New()
	fmt.Fprintln(h, base)
	files := map[string][]byte{}
	for _, name := range probeFiles {
		b, err := probeFS.ReadFile("probe/" + name)
		if err != nil {
			return "", err
		}
		// A checkout with CRLF line endings must still work inside Linux.
		b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		files[name] = b
		h.Write(b)
	}
	image := fmt.Sprintf("curlpeek:%x", h.Sum(nil)[:6])
	if !rebuild {
		if _, err := r.run(ctx, nil, "image", "inspect", image); err == nil {
			return image, nil
		}
	}
	fmt.Fprintln(os.Stderr, "curlpeek: building the sandbox image (first run only)...")
	ctxTar, err := tarball(files)
	if err != nil {
		return "", err
	}
	args := []string{"build", "-t", image, "--build-arg", "BASE=" + base}
	if rebuild {
		args = append(args, "--no-cache", "--pull")
	}
	_, err = r.run(ctx, ctxTar, append(args, "-")...)
	return image, err
}

// runProbe executes the script and returns the files the probe left in /out.
// No host path is ever mounted into the container.
func (r runtime) runProbe(ctx context.Context, image string, script []byte, shell string, args []string, limit time.Duration) (map[string][]byte, error) {
	create := append([]string{"create", "--label", "curlpeek=1", "--memory", "4g", "--pids-limit", "4096",
		image, "/entry.sh", strconv.Itoa(int(limit.Seconds())), shell}, args...)
	idb, err := r.run(ctx, nil, create...)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(string(idb))
	defer func() {
		// Clean up even after Ctrl-C.
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := r.run(c, nil, "rm", "-f", "-v", id); err != nil {
			fmt.Fprintln(os.Stderr, "curlpeek: could not remove container", id)
		}
	}()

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
