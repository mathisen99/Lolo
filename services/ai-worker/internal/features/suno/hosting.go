package suno

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
)

// DownloadAndUpload publishes one finished take as an MP3 on Botbin.
func DownloadAndUpload(ctx context.Context, songURL string) (string, error) {
	return withMP3(ctx, songURL, func(file string) (string, error) {
		link, err := runHostingCommand(ctx, filepath.Dir(file), "botbin", "--output", "viewer", "--", filepath.Base(file))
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
	if _, err := runHostingCommand(ctx, dir, "suno-downloader", "--output", dir, songURL); err != nil {
		return zero, err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.mp3"))
	if err != nil || len(files) != 1 {
		return zero, errors.New("Suno downloader did not save exactly one MP3")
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

func runHostingCommand(ctx context.Context, dir, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, hostingExecutable(bin), args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "TMPDIR="+dir)
	cmd.WaitDelay = 10 * time.Second
	var stdout bytes.Buffer
	stderr := &cappedBuffer{limit: 1024}
	cmd.Stdout = &stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return "", fmt.Errorf("%s: %w: %s", filepath.Base(bin), err, message)
		}
		return "", fmt.Errorf("%s: %w", filepath.Base(bin), err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// cappedBuffer keeps the first limit bytes and discards the rest.
type cappedBuffer struct {
	bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.limit - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
