// Package hostops runs the owner's local diagnostic and maintenance jobs.
package hostops

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

var jobName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func directory() (*os.File, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open(filepath.Join(root, "lolo", "host-jobs"), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	d := os.NewFile(uintptr(fd), "host-jobs")
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || int(st.Uid) != os.Geteuid() || st.Mode&0022 != 0 {
		d.Close()
		return nil, errors.New("unsafe job directory")
	}
	return d, nil
}

func openJob(d *os.File, name string) (*os.File, error) {
	if !jobName.MatchString(name) {
		return nil, errors.New("invalid job name")
	}
	fd, err := unix.Openat(int(d.Fd()), name+".bash", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || int(st.Uid) != os.Geteuid() || st.Mode&0022 != 0 || st.Size > 64<<10 {
		f.Close()
		return nil, errors.New("unsafe job file")
	}
	return f, nil
}

func Jobs() ([]string, error) {
	out := []string{}
	d, err := directory()
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".bash")
		if !ok {
			continue
		}
		f, err := openJob(d, name)
		if err == nil {
			f.Close()
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out, nil
}

func jobSource(name string) (string, error) {
	d, err := directory()
	if err != nil {
		return "", err
	}
	defer d.Close()
	f, err := openJob(d, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if len(data) > 64<<10 {
		return "", errors.New("job too large")
	}
	return string(data), err
}
