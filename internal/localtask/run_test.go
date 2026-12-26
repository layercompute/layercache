//go:build linux || darwin

package localtask

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/artifact"
)

func task() Task {
	return Task{
		Key:    artifact.Key{Integration: "turbo", Project: "relay", Compatibility: "linux-amd64", Native: "cafe0123456789ab"},
		Origin: "github.com/relayphone/relay", TrustScope: "personal:local", Argv: []string{"turbo", "run", "typecheck"},
	}
}

func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func miss(context.Context) bool { return false }

func TestVerifiedRestoreAfterPublication(t *testing.T) {
	dir, root := privateDir(t), t.TempDir()
	ctx := t.Context()
	store, err := artifact.Open(ctx, root, 16<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	key := task().Key
	const output = "expected result"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(output)))
	var checks, runs atomic.Int32
	restore := func(ctx context.Context) bool {
		checks.Add(1)
		_, reader, err := store.Get(ctx, key)
		if err != nil {
			return false
		}
		defer reader.Close()
		data, err := io.ReadAll(reader)
		return err == nil && string(data) == output
	}
	fresh := func(ctx context.Context) error {
		runs.Add(1)
		_, _, err := store.PutVerified(ctx, key, artifact.Metadata{}, strings.NewReader(output), digest)
		return err
	}
	const callers = 6
	done := make(chan error, callers)
	for range callers {
		go func() { done <- Run(ctx, dir, task(), 3*time.Second, restore, fresh) }()
	}
	for range callers {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if checks.Load() != callers || runs.Load() != 1 {
		t.Fatalf("checks=%d runs=%d", checks.Load(), runs.Load())
	}
	// The lock and metadata still exist. A failed digest check must run fresh.
	if err := os.WriteFile(filepath.Join(root, "blobs", "sha256", digest[:2], digest[2:]), []byte("damaged result!"), 0600); err != nil {
		t.Fatal(err)
	}
	want := errors.New("fresh check failed")
	if err := Run(ctx, dir, task(), time.Second, restore, func(context.Context) error { return want }); !errors.Is(err, want) {
		t.Fatal("corrupt hit", err)
	}
}

func TestNoResultSharing(t *testing.T) {
	dir := privateDir(t)
	failure := errors.New("task failed")
	calls := 0
	for _, want := range []error{nil, failure, failure, nil} {
		err := Run(t.Context(), dir, task(), time.Second, miss, func(context.Context) error { calls++; return want })
		if err != want {
			t.Fatal(err)
		}
	}
	if calls != 4 {
		t.Fatalf("fresh runs=%d", calls)
	}
}

func TestOwnerDeath(t *testing.T) {
	const env = "LAYERCACHE_TEST_LOCALTASK_HELPER"
	if dir := os.Getenv(env); dir != "" {
		err := Run(t.Context(), dir, task(), time.Second, miss, func(context.Context) error {
			fmt.Print("!")
			_, err := io.Copy(io.Discard, os.Stdin)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := privateDir(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOwnerDeath$")
	cmd.Env = append(os.Environ(), env+"="+dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	var ready [1]byte
	if _, err := io.ReadFull(out, ready[:]); err != nil || ready[0] != '!' {
		t.Fatal("owner not ready", err)
	}
	unexpected := func(context.Context) bool { t.Fatal("waiter entered while owner held lock"); return false }
	fresh := func(context.Context) error { return nil }
	if err := Run(ctx, dir, task(), 25*time.Millisecond, unexpected, fresh); !errors.Is(err, ErrBusy) {
		t.Fatal("unbounded wait", err)
	}
	wait, stop := context.WithCancel(ctx)
	defer stop()
	timer := time.AfterFunc(15*time.Millisecond, stop)
	defer timer.Stop()
	if err := Run(wait, dir, task(), time.Second, unexpected, fresh); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation", err)
	}
	other := task()
	other.Key.Native += "changed"
	if err := Run(ctx, dir, other, time.Second, miss, fresh); err != nil {
		t.Fatal("distinct work blocked", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("expected process death")
	}
	ran := false
	if err := Run(ctx, dir, task(), time.Second, miss, func(context.Context) error { ran = true; return nil }); err != nil || !ran {
		t.Fatal("no crash recovery", err)
	}
}

func TestIdentity(t *testing.T) {
	name, err := task().lockName()
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Task){
		func(x *Task) { x.Origin += "2" }, func(x *Task) { x.TrustScope += "2" },
		func(x *Task) { x.Key.Integration += "2" }, func(x *Task) { x.Key.Compatibility += "2" },
		func(x *Task) { x.Key.Project += "2" }, func(x *Task) { x.Key.Native += "2" },
		func(x *Task) { x.Key.Ref = "main" }, func(x *Task) { x.Key.Version = "v2" },
		func(x *Task) { x.Argv = []string{"turbo", "run typecheck"} }, func(x *Task) { x.Argv = append(x.Argv, "") },
	} {
		x := task()
		change(&x)
		if got, err := x.lockName(); err != nil || got == name {
			t.Fatalf("identity collision for %+v: %v", x, err)
		}
	}
	for _, change := range []func(*Task){
		func(x *Task) { x.Origin = "" }, func(x *Task) { x.TrustScope = " " },
		func(x *Task) { x.Key.Integration = "" }, func(x *Task) { x.Key.Compatibility = "invalid profile" },
		func(x *Task) { x.Key.Project = "" }, func(x *Task) { x.Key.Native = "" },
		func(x *Task) { x.Argv = nil }, func(x *Task) { x.Argv = []string{"a\x00b"} },
	} {
		x := task()
		change(&x)
		if _, err := x.lockName(); err == nil {
			t.Fatalf("accepted incomplete identity %+v", x)
		}
	}
}

func TestUnsafeDirectoryAndLock(t *testing.T) {
	dir := privateDir(t)
	name, _ := task().lockName()
	if err := os.Symlink(filepath.Join(dir, "target"), filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	public := privateDir(t)
	if err := os.Chmod(public, 0755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, public, "."} {
		err := Run(t.Context(), path, task(), time.Second, miss, func(context.Context) error { t.Fatal("ran"); return nil })
		if err == nil {
			t.Fatal("accepted unsafe path")
		}
	}
}
