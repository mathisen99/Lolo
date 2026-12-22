package suno

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	v1 "lolo.local/contracts/v1"
)

// DownloadAndUpload publishes one finished take as an MP3 on Botbin.
// The downloader reads JPEG, PNG or WebP covers as single images and
// retries encoding without artwork if FFmpeg rejects the cover.
func DownloadAndUpload(ctx context.Context, songURL string) (string, error) {
	return withMP3(ctx, songURL, func(file string) (string, error) {
		token := os.Getenv("BOTBIN_TOKEN")
		if token == "" {
			return "", errors.New("Botbin upload unavailable")
		}
		link, err := runHostingCommand(ctx, filepath.Dir(file), "botbin", token, "--output", "viewer", "--", filepath.Base(file))
		if err != nil {
			return "", err
		}
		if !v1.ViewerURL(link) {
			return "", errors.New("Botbin did not return a viewer link")
		}
		return link, nil
	})
}

// DownloadMP3 returns a private, bounded take for a game bundle.
func DownloadMP3(ctx context.Context, songURL string, max int64) ([]byte, error) {
	return withMP3(ctx, songURL, func(file string) ([]byte, error) {
		f, err := os.Open(file)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, max+1))
		if int64(len(data)) > max {
			return nil, errors.New("Suno MP3 exceeds the game soundtrack limit")
		}
		return data, err
	})
}

func withMP3[T any](ctx context.Context, songURL string, use func(string) (T, error)) (T, error) {
	var zero T
	if !v1.SongURL(songURL) {
		return zero, errors.New("invalid Suno song URL")
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return zero, err
	}
	root := filepath.Join(cache, "lolo-suno")
	if err := os.MkdirAll(root, 0700); err != nil {
		return zero, err
	}
	dir, err := os.MkdirTemp(root, "track-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(dir)
	if _, err := runHostingCommand(ctx, dir, "suno-downloader", "", "--output", dir, songURL); err != nil {
		return zero, err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.mp3"))
	if err != nil || len(files) != 1 {
		return zero, errors.New("Suno downloader did not save exactly one MP3")
	}
	info, err := os.Lstat(files[0])
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 32<<20 {
		return zero, errors.New("invalid Suno MP3")
	}
	return use(files[0])
}

// Source builds may keep the bundled downloader next to the worker. Preserve
// existing service PATH installations and support a per-user Cargo install.
func hostingExecutable(bin string) string {
	if bin == "suno-downloader" {
		if exe, err := os.Executable(); err == nil {
			if file, err := exec.LookPath(filepath.Join(filepath.Dir(exe), bin)); err == nil {
				return file
			}
		}
	}
	if file, err := exec.LookPath(bin); err == nil {
		return file
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return filepath.Join(home, ".local", "bin", bin)
	}
	return bin
}

func runHostingCommand(ctx context.Context, dir, bin, uploadToken string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, hostingExecutable(bin), args...)
	cmd.Dir = dir
	// FFmpeg and the downloader need no provider credentials. Only the
	// uploader gets its scoped token and neither helper needs the real HOME.
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir, "LANG=C.UTF-8"}
	if uploadToken != "" {
		cmd.Env = append(cmd.Env, "BOTBIN_TOKEN="+uploadToken)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	stdout := &cappedBuffer{limit: 4096}
	cmd.Stdout = stdout
	// Stderr can contain signed media URLs, paths and provider errors.
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if uploadToken != "" {
			return "", errors.New("Botbin MP3 upload failed")
		}
		return "", errors.New("Suno MP3 preparation failed")
	}
	return strings.TrimSpace(stdout.buf.String()), nil
}

// cappedBuffer keeps the first limit bytes and discards the rest.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
