package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var binaryPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dokku-event-listener-test")
	if err != nil {
		panic(err)
	}

	binaryPath = filepath.Join(dir, "dokku-event-listener")
	build := exec.Command("go", "build", "-ldflags", "-X main.Version=0.0.0-test", "-o", binaryPath, ".")
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		os.RemoveAll(dir)
		panic(err)
	}

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// lockedBuffer is a bytes.Buffer that is safe to read while a process writes
// to it
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runBinary runs the built binary and returns its stdout, stderr and exit code
func runBinary(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(binaryPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()

	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("running %v: %v", args, err)
	}
	return stdout.String(), stderr.String(), code
}

// runWatch starts the binary against an unreachable docker daemon, waits for
// it to report the failed connection, stops it with SIGTERM and returns its
// stderr and exit code
func runWatch(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(binaryPath, args...)
	cmd.Env = append(os.Environ(), "DOCKER_HOST=unix:///nonexistent")
	var stderr lockedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting %v: %v", args, err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(stderr.String(), "docker_disconnected") && !strings.Contains(stderr.String(), "USAGE") {
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			cmd.Wait()
			t.Fatalf("%v never reported docker_disconnected, stderr: %s", args, stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("signalling %v: %v", args, err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		<-done
		t.Fatalf("%v did not exit within 5s of SIGTERM", args)
	}

	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("waiting for %v: %v", args, err)
	}
	return stderr.String(), code
}

func TestDefaultArgs(t *testing.T) {
	tests := []struct {
		args []string
		want []string
	}{
		{args: []string{}, want: []string{"watch"}},
		{args: []string{"--debug"}, want: []string{"watch", "--debug"}},
		{args: []string{"-q", "--no-color"}, want: []string{"watch", "-q", "--no-color"}},
		{args: []string{"--help"}, want: []string{"--help"}},
		{args: []string{"-h"}, want: []string{"-h"}},
		{args: []string{"--version"}, want: []string{"--version"}},
		{args: []string{"-v"}, want: []string{"-v"}},
		{args: []string{"--no-color", "--help"}, want: []string{"--no-color", "--help"}},
		{args: []string{"--debug", "version"}, want: []string{"--debug", "version"}},
		{args: []string{"watch"}, want: []string{"watch"}},
		{args: []string{"version"}, want: []string{"version"}},
		{args: []string{"help", "watch"}, want: []string{"help", "watch"}},
	}

	for _, tt := range tests {
		if got := defaultArgs(tt.args); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("defaultArgs(%q) = %q, want %q", tt.args, got, tt.want)
		}
	}
}

func TestCLIExitsZero(t *testing.T) {
	for _, args := range [][]string{
		{"--version"},
		{"version"},
		{"--help"},
		{"help"},
		{"watch", "--help"},
		{"help", "watch"},
		{"examples"},
	} {
		stdout, stderr, code := runBinary(t, args...)
		if code != 0 {
			t.Errorf("%v exited %d, want 0, stderr: %s", args, code, stderr)
		}
		if stdout == "" {
			t.Errorf("%v printed nothing to stdout", args)
		}
	}
}

func TestCLIVersion(t *testing.T) {
	stdout, _, _ := runBinary(t, "version")
	if strings.TrimSpace(stdout) != "0.0.0-test" {
		t.Errorf("version printed %q, want 0.0.0-test", stdout)
	}
}

func TestCLIHelpListsCommands(t *testing.T) {
	stdout, _, _ := runBinary(t, "--help")
	for _, name := range []string{"watch", "version"} {
		if !strings.Contains(stdout, "\n  "+name+" ") {
			t.Errorf("--help does not list %q:\n%s", name, stdout)
		}
	}
}

func TestCLIWatchHelpListsFlags(t *testing.T) {
	stdout, _, _ := runBinary(t, "watch", "--help")
	for _, flag := range []string{"--debug", "--no-color", "--quiet"} {
		if !strings.Contains(stdout, flag) {
			t.Errorf("watch --help does not list %s:\n%s", flag, stdout)
		}
	}
}

func TestCLIUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"watch", "--bogus"},
		{"--bogus"},
	} {
		_, stderr, code := runBinary(t, args...)
		if code != 2 {
			t.Errorf("%v exited %d, want 2, stderr: %s", args, code, stderr)
		}
	}

	_, stderr, code := runBinary(t, "nope")
	if code != 127 {
		t.Errorf("unknown command exited %d, want 127, stderr: %s", code, stderr)
	}
}

func TestCLINoColor(t *testing.T) {
	cmd := exec.Command(binaryPath, "--no-color", "--help")
	cmd.Env = append(os.Environ(), "FORCE_COLOR=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--no-color --help: %v", err)
	}
	if strings.Contains(string(out), "\x1b[") {
		t.Errorf("--no-color printed color escape codes:\n%q", out)
	}
	if !strings.Contains(string(out), "COMMANDS") {
		t.Errorf("--no-color --help did not print the top-level help:\n%s", out)
	}
}

func TestCLIWatchRunsByDefault(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"watch"},
		{"--debug"},
	} {
		stderr, code := runWatch(t, args...)
		if code != 0 {
			t.Errorf("%v exited %d after SIGTERM, want 0, stderr: %s", args, code, stderr)
		}
		if strings.Contains(stderr, "USAGE") {
			t.Errorf("%v printed help instead of watching:\n%s", args, stderr)
		}
		if !strings.Contains(stderr, "connecting_to_docker") {
			t.Errorf("%v did not log connecting_to_docker:\n%s", args, stderr)
		}
	}
}

func TestCLIWatchQuiet(t *testing.T) {
	stderr, code := runWatch(t, "--quiet")
	if code != 0 {
		t.Errorf("--quiet exited %d after SIGTERM, want 0, stderr: %s", code, stderr)
	}
	if strings.Contains(stderr, "connecting_to_docker") {
		t.Errorf("--quiet logged info message connecting_to_docker:\n%s", stderr)
	}
	if !strings.Contains(stderr, "docker_disconnected") {
		t.Errorf("--quiet hid error docker_disconnected:\n%s", stderr)
	}
}
