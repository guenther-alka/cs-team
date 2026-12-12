package ha

// 0.84.2: the ZFS calls of the built-in replication. The data folder must be its own ZFS filesystem.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// zfsBin, zfsOut and zfsStream are variables so that tests run without ZFS.
var zfsBin = func() string {
	if p, err := exec.LookPath("zfs"); err == nil {
		return p
	}
	for _, f := range []string{"/usr/sbin/zfs", "/sbin/zfs", "/usr/local/sbin/zfs", "/usr/local/zfs/bin/zfs", "/usr/local/bin/zfs", "/opt/homebrew/bin/zfs"} {
		if _, err := os.Stat(f); err == nil {
			return f
		}
	}
	return "zfs"
}

var zfsOut = func(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var out, errb strings.Builder
	c := exec.CommandContext(ctx, zfsBin(), args...)
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		return out.String(), fmt.Errorf("zfs %s: %v %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimRight(out.String(), "\r\n"), nil
}

// zfsStream runs zfs with the given stdin/stdout (send and receive).
var zfsStream = func(ctx context.Context, in io.Reader, out io.Writer, args ...string) error {
	var errb strings.Builder
	c := exec.CommandContext(ctx, zfsBin(), args...)
	c.Stdin, c.Stdout, c.Stderr = in, out, &errb
	if err := c.Run(); err != nil {
		return fmt.Errorf("zfs %s: %v %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return nil
}

func lines(s string) []string {
	var l []string
	for _, x := range strings.Split(s, "\n") {
		if x = strings.TrimSpace(x); x != "" {
			l = append(l, x)
		}
	}
	return l
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	return strings.EqualFold(a, b)
}

// Dataset returns the ZFS filesystem mounted exactly at dir.
func Dataset(dir string) (string, error) {
	out, err := zfsOut("list", "-H", "-t", "filesystem", "-o", "name,mountpoint")
	if err != nil {
		return "", err
	}
	for _, l := range lines(out) {
		if f := strings.SplitN(l, "\t", 2); len(f) == 2 && filepath.IsAbs(f[1]) && samePath(f[1], dir) {
			return f[0], nil
		}
	}
	return "", fmt.Errorf("%s is not the mountpoint of its own ZFS filesystem", dir)
}

func datasets(ds string) ([]string, error) {
	out, err := zfsOut("list", "-H", "-r", "-t", "filesystem,volume", "-o", "name", ds)
	return lines(out), err
}

// SetReadonly sets readonly on the filesystem, all children inherit it.
func SetReadonly(ds string, on bool) error {
	l, err := datasets(ds)
	if err != nil {
		return err
	}
	v := "off"
	if on {
		v = "on"
	}
	if _, err := zfsOut("set", "readonly="+v, ds); err != nil {
		return err
	}
	for _, c := range l {
		if c != ds {
			if _, err := zfsOut("inherit", "readonly", c); err != nil {
				return err
			}
		}
	}
	return nil
}

const snapPrefix = "cs-ha_"

// haSnaps: the cs-ha snapshot names (without dataset) of ds, oldest first.
func haSnaps(ds string) ([]string, error) {
	out, err := zfsOut("list", "-H", "-t", "snapshot", "-o", "name", "-s", "creation", "-d", "1", ds)
	if err != nil {
		return nil, err
	}
	var l []string
	for _, x := range lines(out) {
		if _, s, ok := strings.Cut(x, "@"); ok && strings.HasPrefix(s, snapPrefix) {
			l = append(l, s)
		}
	}
	return l, nil
}

// changedSince: true when any filesystem below ds has data written after snapshot snap (or lacks the snapshot).
func changedSince(ds, snap string) (bool, error) {
	l, err := datasets(ds)
	if err != nil {
		return false, err
	}
	for _, d := range l {
		out, err := zfsOut("get", "-H", "-p", "-o", "value", "written@"+snap, d)
		if err != nil {
			return true, nil // no such snapshot on this child
		}
		if v := strings.TrimSpace(out); v != "0" {
			return true, nil
		}
	}
	return false, nil
}

func checkSnapName(s string) error {
	if s == "" {
		return nil
	}
	if !strings.HasPrefix(s, snapPrefix) || strings.ContainsAny(s, "@/ \t\r\n;'\"") {
		return errors.New("bad snapshot name")
	}
	return nil
}
