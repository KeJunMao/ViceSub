package live

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"vicesub/internal/sub"
	"vicesub/internal/win"
)

func TestSessionChild(t *testing.T) {
	if os.Getenv("VICESUB_CHILD") != "1" {
		t.Skip("helper process")
	}
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
}

func TestAudioMonitor(t *testing.T) {
	start := time.Unix(100, 0)
	monitor := audioMonitor{started: start}
	expect := func(elapsed time.Duration, want AudioState) {
		t.Helper()
		if got := monitor.state(start.Add(elapsed)); got != want {
			t.Fatalf("after %s got %d, want %d", elapsed, got, want)
		}
	}
	expect(0, Connecting)
	expect(2999*time.Millisecond, Connecting)
	expect(3*time.Second, stalled)
	for second := 4; second <= 10; second++ {
		elapsed := time.Duration(second) * time.Second
		monitor.observe(win.Packet{Time: start.Add(elapsed), PCM: []float64{0, 0}})
		expect(elapsed, Silent)
	}
	monitor.observe(win.Packet{Time: start.Add(11 * time.Second), PCM: []float64{0, -.01}})
	expect(11*time.Second, Receiving)
	monitor.observe(win.Packet{Time: start.Add(12 * time.Second), PCM: []float64{0, 0}})
	expect(12*time.Second, Receiving)
	expect(13*time.Second, Connecting)
	monitor.observe(win.Packet{Time: start.Add(14 * time.Second), PCM: []float64{0, 0}})
	expect(14*time.Second, Silent)
	expect(17*time.Second, stalled)
	monitor.observe(win.Packet{Time: start.Add(18 * time.Second), PCM: []float64{0}, Side: []float64{.03}})
	expect(18*time.Second, Receiving)
}

func TestPausedSessionFollowsProcess(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, path, "-test.run=^TestSessionChild$")
	child.Env = append(os.Environ(), "VICESUB_CHILD=1")
	child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	pid := uint32(child.Process.Pid)
	options := Options{Target: win.Process{Name: filepath.Base(path), ID: pid}, Paused: true}
	events := make(chan Status, 4)
	go Run(ctx, nil, options, nil, func(status Status) { events <- status })
	expect := func(id uint32) {
		t.Helper()
		select {
		case event := <-events:
			if event.PID != id || event.Plays != (sub.Plays{}) || event.Dispatch.Active() || event.Audio != Connecting {
				t.Fatal(event)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	expect(pid)
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	expect(0)
}

func TestReconnect(t *testing.T) {
	if os.Getenv("VICESUB_TEST_AUDIO") == "" {
		t.Skip("requires Windows audio endpoint")
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "vicesub-child-"+strconv.Itoa(os.Getpid())+".exe")
	if err := os.WriteFile(path, binary, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	options := Options{Target: win.Process{Name: filepath.Base(path)}, Background: true, Styles: sub.Defaults()}
	events := make(chan Status, 16)
	expect := func(id uint32, audio AudioState) {
		t.Helper()
		select {
		case status := <-events:
			if status.PID != id || status.Audio != audio || status.Failure || id == 0 && (status.Area.Width != 0 || status.Plays != (sub.Plays{})) {
				t.Fatal(status)
			}
			t.Log(status.Message)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	for attempt := range 2 {
		child := exec.CommandContext(ctx, path, "-test.run=^TestSessionChild$")
		child.Env = append(os.Environ(), "VICESUB_CHILD=1")
		child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		input, err := child.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = child.Start(); err != nil {
			t.Fatal(err)
		}
		if attempt == 0 {
			go Run(ctx, nil, options, nil, func(status Status) { events <- status })
		}
		expect(uint32(child.Process.Pid), Connecting)
		expect(uint32(child.Process.Pid), Silent)
		if err = input.Close(); err != nil {
			t.Fatal(err)
		}
		if err = child.Wait(); err != nil {
			t.Fatal(err)
		}
		expect(0, Connecting)
	}
}
