package python

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed lolo_http.py
var httpModule []byte

type Output struct {
	File []byte `json:"-"`
	Text string `json:"output"`
	Exit int    `json:"exit_code"`
}
type capture struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	truncated bool
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := min(len(p), 8192-c.buf.Len())
	c.buf.Write(p[:n])
	if n < len(p) {
		c.truncated = true
	}
	return len(p), nil
}
func Run(ctx context.Context, venv, code string, network bool, urls []string) (Output, error) {
	return run(ctx, venv, code, network, urls, nil, false)
}
func RunFile(ctx context.Context, venv, code string, input ...[]byte) (Output, error) {
	return run(ctx, venv, code, false, nil, input, true)
}
func run(ctx context.Context, venv, code string, network bool, urls []string, input [][]byte, file bool) (Output, error) {
	if len(code) > 24<<10 || strings.TrimSpace(code) == "" {
		return Output{}, errors.New("invalid_code")
	}
	if !filepath.IsAbs(venv) {
		return Output{}, errors.New("python_unconfigured")
	}
	interp, err := filepath.EvalSymlinks(filepath.Join(venv, "bin", "python"))
	if err != nil || !strings.HasPrefix(interp, "/usr/bin/python") {
		return Output{}, errors.New("python_unconfigured")
	}
	dir, err := os.MkdirTemp("", "lolo-python-")
	if err != nil {
		return Output{}, errors.New("python_unavailable")
	}
	defer os.RemoveAll(dir)
	args := []string{"--unshare-all", "--unshare-user", "--disable-userns", "--new-session", "--die-with-parent", "--cap-drop", "ALL", "--clearenv",
		"--ro-bind", "/usr/lib", "/usr/lib", "--ro-bind-try", "/lib64", "/lib64", "--symlink", "usr/lib", "/lib",
		"--ro-bind", interp, "/usr/bin/python", "--symlink", "python", "/usr/bin/python3",
		"--ro-bind", venv, "/venv", "--dev-bind", "/dev/null", "/dev/null", "--dev-bind", "/dev/urandom", "/dev/urandom",
		"--size", "33554432", "--tmpfs", "/tmp", "--setenv", "HOME", "/tmp", "--setenv", "OPENBLAS_NUM_THREADS", "1", "--setenv", "OMP_NUM_THREADS", "1", "--setenv", "PATH", "/venv/bin", "--chdir", "/tmp"}
	// Keep Pillow's native ImageMath extension out of the sandbox while the
	// pinned wheels are affected by GHSA-rr9w-vmjp-9cg9. Mask the file in
	// this mount namespace only, including any system copy under /usr/lib.
	for _, root := range []struct{ host, guest string }{{filepath.Join(venv, "lib"), "/venv/lib"}, {"/usr/lib", "/usr/lib"}} {
		for _, pattern := range []string{"python*/site-packages/PIL/_imagingmath*.so", "python*/dist-packages/PIL/_imagingmath*.so"} {
			paths, err := fs.Glob(os.DirFS(root.host), pattern)
			if err != nil {
				return Output{}, errors.New("python_unavailable")
			}
			for _, name := range paths {
				args = append(args, "--ro-bind", "/dev/null", filepath.Join(root.guest, name))
			}
		}
	}
	resultPath := filepath.Join(dir, "result")
	if file {
		if e := os.WriteFile(resultPath, nil, 0600); e != nil {
			return Output{}, e
		}
		args = append(args, "--dir", "/outputs", "--bind", resultPath, "/outputs/result")
		if len(input) > 0 {
			args = append(args, "--dir", "/inputs")
		}
		for i, data := range input {
			name := "source"
			if i > 0 {
				name += strconv.Itoa(i + 1)
			}
			in := filepath.Join(dir, name)
			if e := os.WriteFile(in, data, 0600); e != nil {
				return Output{}, e
			}
			args = append(args, "--ro-bind", in, "/inputs/"+name)
		}
	}
	if name := filepath.Base(interp); name != "python" && name != "python3" {
		args = append(args, "--symlink", "python", "/usr/bin/"+name)
	}
	if network {
		if len(urls) == 0 {
			return Output{}, errors.New("no_observed_public_urls")
		}
		stop, err := broker(ctx, dir, urls)
		if err != nil {
			return Output{}, errors.New("network_unavailable")
		}
		defer stop()
		module := filepath.Join(dir, "lolo_http.py")
		if os.WriteFile(module, httpModule, 0600) != nil {
			return Output{}, errors.New("network_unavailable")
		}
		args = append(args, "--ro-bind", module, "/opt/lolo_http.py", "--ro-bind", filepath.Join(dir, "fetch.sock"), "/run/lolo-fetch.sock")
	}
	args = append(args, "--remount-ro", "/", "--", "/venv/bin/python", "-IB", "-c", "import sys; sys.path.append('/opt'); exec(compile(sys.stdin.buffer.read(), '<irc>', 'exec'))")
	unit := "lolo-python-" + strings.ToLower(rand.Text()) + ".service"
	limits := []string{"--user", "--quiet", "--pipe", "--wait", "--collect", "--unit=" + unit, "--property=NoNewPrivileges=yes", "--property=MemoryMax=384M", "--property=MemorySwapMax=0", "--property=TasksMax=16", "--property=CPUQuota=100%", "--property=LimitCPU=8", "--property=LimitFSIZE=33554432", "--property=LimitNOFILE=64", "--property=LimitCORE=0", "--property=RuntimeMaxSec=15s", "--property=TimeoutStopSec=1s", "--property=KillMode=control-group", "--property=SystemCallFilter=~@keyring @debug @raw-io @module @reboot @swap bpf perf_event_open io_uring_setup", "--", "/usr/bin/bwrap"}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", append(limits, args...)...)
	cmd.Stdin = strings.NewReader(code)
	var log capture
	cmd.Stdout = &log
	cmd.Stderr = &log
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		exec.CommandContext(cleanup, "/usr/bin/systemctl", "--user", "stop", unit).Run()
		return Output{}, errors.New("python_timeout")
	}
	if log.truncated {
		return Output{}, errors.New("python_output_limit")
	}
	output := Output{Text: strings.ToValidUTF8(log.buf.String(), "�")}
	if err != nil {
		if cmd.ProcessState == nil || !strings.Contains(output.Text, "<irc>") {
			return Output{}, errors.New("python_failed_or_resource_limited")
		}
		output.Exit = cmd.ProcessState.ExitCode()
		return output, errors.New("python_error")
	}
	if file {
		st, e := os.Stat(resultPath)
		if e != nil || st.Size() == 0 || st.Size() > 8<<20 {
			return output, errors.New("missing_or_oversized_output_file")
		}
		output.File, e = os.ReadFile(resultPath)
		return output, e
	}
	if strings.TrimSpace(output.Text) == "" {
		return output, errors.New("python_no_output")
	}
	return output, nil
}
