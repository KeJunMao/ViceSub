package live

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
	time.Sleep(1300 * time.Millisecond)
}

func TestReconnect(t *testing.T) {
	if os.Getenv("VICESUB_TEST_AUDIO") == "" {
		t.Skip("requires Windows audio endpoint")
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	options := Options{Target: win.Process{Name: filepath.Base(path)}, Background: true, Styles: sub.Defaults()}
	events := make(chan Status, 16)
	go Run(ctx, nil, options, nil, func(status Status) { events <- status })
	expect := func(id uint32) {
		t.Helper()
		select {
		case status := <-events:
			if status.PID != id || status.Failure || id == 0 && (status.Area.Width != 0 || status.Plays != (sub.Plays{})) {
				t.Fatal(status)
			}
			t.Log(status.Message)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	expect(0)
	for range 2 {
		child := exec.CommandContext(ctx, path, "-test.run=^TestSessionChild$")
		child.Env = append(os.Environ(), "VICESUB_CHILD=1")
		child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err = child.Start(); err != nil {
			t.Fatal(err)
		}
		expect(uint32(child.Process.Pid))
		if err = child.Wait(); err != nil {
			t.Fatal(err)
		}
		expect(0)
	}
}
