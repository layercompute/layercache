//go:build linux || darwin

// Package localtask serializes identical native work for cooperating callers
// on one host. It never stores task results or authorizes CI reuse.
package localtask

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/compatibility"
	"golang.org/x/sys/unix"
)

// Task requires the complete native input fingerprint in Key.Native, including
// relevant workspace, toolchain and environment inputs. Origin and TrustScope
// must identify the repository and the authorized cache partition.
type Task struct {
	Key                artifact.Key
	Origin, TrustScope string
	Argv               []string
}

func (t Task) lockName() (string, error) {
	k := t.Key
	fields := []string{k.Integration, k.Project, k.Compatibility, k.Native, t.Origin, t.TrustScope}
	for _, s := range fields {
		if strings.TrimSpace(s) == "" {
			return "", errors.New("incomplete local task identity")
		}
	}
	if err := compatibility.Validate(k.Compatibility); err != nil {
		return "", err
	}
	if len(t.Argv) == 0 || strings.TrimSpace(t.Argv[0]) == "" {
		return "", errors.New("missing local task command")
	}
	// Preserve argument boundaries and arbitrary non-UTF-8 argument bytes.
	// Only the digest reaches disk.
	h := sha256.New()
	for _, s := range append(append(fields, k.Version, k.Ref), t.Argv...) {
		if strings.IndexByte(s, 0) >= 0 {
			return "", errors.New("NUL in local task identity")
		}
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return fmt.Sprintf("task-v1-%x.lock", h.Sum(nil)), nil
}

// ErrBusy means the wait budget expired before either callback ran.
var ErrBusy = errors.New("local task still in progress")

// Run holds exclusive ownership from the native restore through any fresh
// work and publication. Every caller, including a waiter, must independently
// verify and materialize its own outputs in restore. Return false on any miss
// or unavailable evidence. The wait budget limits only acquisition. Both
// callbacks use the caller's context and must finish synchronously.
//
// dir must be a stable, private local directory shared by cooperating callers.
// Never remove lock files while the directory is in use.
func Run(ctx context.Context, dir string, task Task, wait time.Duration, restore func(context.Context) bool, fresh func(context.Context) error) error {
	if restore == nil || fresh == nil {
		return errors.New("local task requires both callbacks")
	}
	return RunNative(ctx, dir, task, wait, func(ctx context.Context, _ bool) error {
		hit := restore(ctx)
		if err := ctx.Err(); err != nil || hit {
			return err
		}
		return fresh(ctx)
	})
}

// RunNative is for clients like Turbo that combine verified restore, execution
// on a miss and publication in one command. Every caller runs that command.
// The callback receives whether another owner delayed acquisition so the
// caller can revalidate a plan made before waiting.
func RunNative(ctx context.Context, dir string, task Task, wait time.Duration, run func(ctx context.Context, waited bool) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsAbs(dir) || wait <= 0 || run == nil {
		return errors.New("local task requires an absolute directory, positive wait and native command")
	}
	name, err := task.lockName()
	if err != nil {
		return err
	}
	root, err := unix.Open(filepath.Clean(dir), unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(root)
	var info unix.Stat_t
	if err := unix.Fstat(root, &info); err != nil || info.Uid != uint32(os.Geteuid()) || info.Mode&0777 != 0700 {
		return errors.New("local task directory must be private and current-owned")
	}
	fd, err := unix.Openat(root, name, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	// Close releases the kernel lock even after a panic. Process death also
	// releases it. Unlinking could split contenders across different inodes.
	defer unix.Close(fd)
	if err := unix.Fstat(fd, &info); err != nil || info.Uid != uint32(os.Geteuid()) || info.Mode&unix.S_IFMT != unix.S_IFREG || info.Mode&0777 != 0600 || info.Nlink != 1 {
		return errors.New("unsafe local task lock")
	}
	waited, err := acquire(ctx, fd, wait)
	if err != nil {
		return err
	}
	return run(ctx, waited)
}

func acquire(ctx context.Context, fd int, wait time.Duration) (bool, error) {
	waited := false
	waitCtx, cancel := context.WithTimeoutCause(ctx, wait, ErrBusy)
	defer cancel()
	for delay := 5 * time.Millisecond; ; delay = min(2*delay, 80*time.Millisecond) {
		if err := context.Cause(waitCtx); err != nil {
			return false, err
		}
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return waited, context.Cause(waitCtx)
		}
		if err != unix.EWOULDBLOCK && err != unix.EAGAIN && err != unix.EINTR {
			return false, err
		}
		waited = true
		select {
		case <-waitCtx.Done():
			return waited, context.Cause(waitCtx)
		case <-time.After(delay):
		}
	}
}
