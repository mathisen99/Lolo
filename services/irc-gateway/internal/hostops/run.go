package hostops

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
)

const MaxShellBytes = 16 << 10

type Output struct {
	Text      string `json:"output,omitempty"`
	Exit      int    `json:"exit_code"`
	Truncated bool   `json:"truncated,omitempty"`
	Withheld  bool   `json:"output_withheld,omitempty"`
}

type capture struct {
	buf       bytes.Buffer
	truncated bool
}

func (c *capture) Write(p []byte) (int, error) {
	n := min(len(p), 6144-c.buf.Len())
	c.buf.Write(p[:n])
	if n < len(p) {
		c.truncated = true
	}
	return len(p), nil
}

func diagnosticCommand() []string {
	args := []string{"/usr/bin/bwrap", "--unshare-all", "--unshare-user", "--disable-userns", "--new-session", "--die-with-parent", "--cap-drop", "ALL", "--clearenv",
		"--ro-bind", "/usr/bin", "/usr/bin", "--ro-bind", "/usr/lib", "/usr/lib", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib", "/lib64",
		"--dev-bind", "/dev/null", "/dev/null", "--dev-bind", "/dev/urandom", "/dev/urandom"}
	args = append(args, "--ro-bind-try", "/sys/fs/cgroup", "/sys/fs/cgroup", "--ro-bind-try", "/etc/os-release", "/etc/os-release")
	for _, file := range []string{"/proc/meminfo", "/proc/stat", "/proc/loadavg", "/proc/uptime", "/proc/cpuinfo", "/proc/diskstats", "/proc/vmstat", "/proc/pressure"} {
		args = append(args, "--ro-bind-try", file, file)
	}
	return append(args, "--size", "16777216", "--tmpfs", "/tmp", "--setenv", "HOME", "/tmp", "--setenv", "PATH", "/usr/bin", "--setenv", "LC_ALL", "C", "--chdir", "/tmp", "--remount-ro", "/", "--", "/usr/bin/bash", "--noprofile", "--norc", "-s")
}

// Run starts a host operation under the user manager and ties its process group
// to the request. The caller verifies the owner before allowing host execution.
func Run(ctx context.Context, action, input string) (Output, string) {
	out := Output{Exit: -1}
	if os.Geteuid() == 0 {
		return out, "requires_user_service"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return out, "host_unavailable"
	}
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	unit := "lolo-host-" + strings.ToLower(rand.Text()) + ".service"
	limit := 90 * time.Second
	args := []string{"--user", "--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + unit,
		"--property=UMask=0077", "--property=KillMode=control-group", "--property=TimeoutStopSec=1s", "--working-directory=" + home}
	if action == "shell" {
		limit = v1.RequestTimeout
		if deadline, ok := ctx.Deadline(); ok {
			limit = time.Until(deadline)
		}
		if limit <= 0 {
			return out, "cancelled"
		}
	} else {
		args = append(args, "--property=NoNewPrivileges=yes", "--property=MemoryMax=384M",
			"--property=MemorySwapMax=0", "--property=TasksMax=48", "--property=LimitCORE=0")
	}
	args = append(args, fmt.Sprintf("--property=RuntimeMaxSec=%dms", max(1, limit.Milliseconds())))
	source := input
	switch action {
	case "shell":
		if strings.TrimSpace(input) == "" || len(input) > MaxShellBytes || strings.ContainsRune(input, 0) {
			return out, "invalid_arguments"
		}
		path := os.Getenv("PATH")
		if path == "" {
			path = "/usr/local/bin:/usr/bin"
		}
		path = filepath.Join(home, ".local", "bin") + ":" + filepath.Join(home, "bin") + ":" + path
		args = append(args, "--setenv=HOME="+home, "--setenv=PATH="+path, "--", "/usr/bin/bash", "--noprofile", "--norc", "-s")
	case "diagnostics":
		if strings.TrimSpace(input) == "" || len(input) > 4096 {
			return out, "invalid_arguments"
		}
		args = append(args, "--property=CPUQuota=100%", "--property=LimitFSIZE=16777216", "--property=SystemCallFilter=~@keyring @debug @raw-io @module @reboot @swap bpf perf_event_open io_uring_setup", "--")
		args = append(args, diagnosticCommand()...)
	case "ping":
		if !pingTarget(input) {
			return out, "invalid_arguments"
		}
		args = append(args, "--", "/usr/bin/ping", "-n", "-c", "1", "-W", "2", "-w", "4", "--", input)
		source = ""
	case "job":
		source, err = jobSource(input)
		if err != nil {
			return out, "job_unavailable"
		}
		args = append(args, "--", "/usr/bin/env", "-i", "HOME="+home, "PATH=/usr/bin", "LC_ALL=C", "XDG_RUNTIME_DIR="+runtime, "/usr/bin/bash", "--noprofile", "--norc", "-s")
	default:
		return out, "invalid_arguments"
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", args...)
	cmd.Env = []string{"HOME=" + home, "XDG_RUNTIME_DIR=" + runtime, "PATH=/usr/bin", "LC_ALL=C"}
	var log, stderr capture
	cmd.Stdin = strings.NewReader(source)
	cmd.Stdout, cmd.Stderr = &log, &log
	if action == "shell" {
		// Prefer a command's result over tracing and progress printed to stderr.
		cmd.Stderr = &stderr
	}
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		cleanup, stop := context.WithTimeout(context.Background(), 4*time.Second)
		defer stop()
		stopCmd := exec.CommandContext(cleanup, "/usr/bin/systemctl", "--user", "stop", unit)
		stopCmd.Env = cmd.Env
		_ = stopCmd.Run()
		return out, "cancelled"
	}
	if cmd.ProcessState == nil {
		return out, "host_unavailable"
	}
	if stderr.buf.Len() != 0 {
		if log.buf.Len() != 0 {
			_, _ = log.Write([]byte("\n[stderr]\n"))
		}
		_, _ = log.Write(stderr.buf.Bytes())
		log.truncated = log.truncated || stderr.truncated
	}
	out.Text = strings.ToValidUTF8(log.buf.String(), "�")
	out.Truncated = log.truncated
	out.Exit = cmd.ProcessState.ExitCode()
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return Output{Exit: -1}, "host_unavailable"
		}
		return out, "command_failed"
	}
	return out, "ok"
}
