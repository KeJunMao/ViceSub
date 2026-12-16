package win

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestStereoDownsampling(t *testing.T) {
	const frames = 1003
	stereo := make([]int16, 2*frames)
	for frame := range frames {
		left := int16(30000 * math.Sin(.034*float64(frame)))
		stereo[frame*2] = left
		stereo[frame*2+1] = left
		if frame >= 500 {
			stereo[frame*2+1] = -left
		}
	}
	mid, side := downsampler().stereo(stereo, frames)
	if len(mid) != frames/4 || len(side) != len(mid) || cap(mid) != len(mid) {
		t.Fatal("inconsistent channel lengths")
	}
	if slices.Max(side[:125]) != 0 || slices.Min(side[:125]) != 0 || slices.Max(mid[:125]) < .8 ||
		slices.Max(mid[141:]) != 0 || slices.Min(mid[141:]) != 0 || slices.Max(side[141:]) < .8 {
		t.Fatal("in-phase and anti-phase signals leaked across channels")
	}
	filter := downsampler()
	var joinedMid, joinedSide []float64
	for first := 0; first < frames; first += 79 {
		end := min(first+79, frames)
		center, difference := filter.stereo(stereo[first*2:end*2], end-first)
		joinedMid, joinedSide = append(joinedMid, center...), append(joinedSide, difference...)
	}
	if !slices.Equal(mid, joinedMid) || !slices.Equal(side, joinedSide) {
		t.Fatal("packet boundaries changed stereo timing")
	}
	center, difference := filter.stereo(nil, 160)
	if center[len(center)-1] != 0 || difference[len(difference)-1] != 0 {
		t.Fatal("a silent packet retained previous audio")
	}
	filter.stereo(stereo[:64], 32)
	filter.reset()
	resetMid, resetSide := filter.stereo(stereo, frames)
	if !slices.Equal(mid, resetMid) || !slices.Equal(side, resetSide) {
		t.Fatal("reset filter did not match fresh downsampler")
	}
}

func TestProcessAlive(t *testing.T) {
	if alive, ok := ProcessAlive(uint32(os.Getpid())); !ok || !alive {
		t.Fatalf("current process reported dead: alive=%v ok=%v", alive, ok)
	}
	if alive, ok := ProcessAlive(0); !ok || alive {
		t.Fatalf("pid 0 reported alive: alive=%v ok=%v", alive, ok)
	}
}

func TestActivationCancellation(t *testing.T) {
	released := 0
	client := &object{table: &[15]uintptr{2: windows.NewCallback(func(*object) uintptr {
		released++
		return 0
	})}}
	handler := newCompletion()
	handler.refs.Add(1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if result, err := handler.wait(ctx); result != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(result, err)
	}
	release(handler)
	if _, ok := pendingActivations.Load(handler); !ok {
		t.Fatal("released handler before Windows finished activation")
	}
	handler.client = client
	close(handler.done)
	release(handler)
	if _, ok := pendingActivations.Load(handler); ok || released != 1 {
		t.Fatal("late completion leaked the client or handler")
	}

	handler = newCompletion()
	handler.client = client
	close(handler.done)
	result, err := handler.wait(t.Context())
	release(handler)
	if result != client || err != nil || released != 1 {
		t.Fatal("activation did not transfer ownership to capture")
	}
}

func TestProcessSelection(t *testing.T) {
	list := []Process{{55, "vodka.exe"}, {76, "vodka.exe"}}
	target := Process{76, "VODKA.exe"}
	if Find(list, target).ID != 76 || Find(list[:1], target).ID != 55 || Find(nil, target).ID != 0 {
		t.Fatal("reconnect")
	}
	if procs, err := Processes(); err != nil || len(procs) == 0 {
		t.Fatal(err)
	}
}

func TestSameNameWindows(t *testing.T) {
	list := []Process{{76, "vodka.exe"}, {55, "VODKA.exe"}, {39, "other.exe"}}
	areas := map[uint32]Area{39: {Width: 3840, Height: 2160}}
	window := func(pid uint32) Area { return areas[pid] }
	target := Process{Name: "vodka.exe"}
	if find(list, target, window).ID != 55 {
		t.Fatal("unstable fallback while both windows are hidden")
	}
	areas[76] = Area{Width: 1920, Height: 1080}
	if find(list, target, window).ID != 76 {
		t.Fatal("preferred a windowless process")
	}
	areas[55] = Area{Width: 480, Height: 270}
	if find(list, target, window).ID != 76 {
		t.Fatal("preferred a smaller window")
	}
	target.ID = 55
	if find(list, target, window).ID != 55 {
		t.Fatal("ignored explicit PID")
	}
}

func TestLoopback(t *testing.T) {
	if os.Getenv("VICESUB_TEST_AUDIO") == "" {
		t.Skip("requires Windows audio endpoint")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	packets := make(chan Packet, 128)
	done := make(chan error, 1)
	go func() { done <- Capture(ctx, uint32(os.Getpid()), packets) }()
	var wave bytes.Buffer
	wave.WriteString("RIFF")
	binary.Write(&wave, binary.LittleEndian, uint32(88236))
	wave.WriteString("WAVEfmt ")
	binary.Write(&wave, binary.LittleEndian, []uint32{16, 65537, 44100, 88200, 1048578})
	wave.WriteString("data")
	binary.Write(&wave, binary.LittleEndian, uint32(88200))
	for index := range 44100 {
		binary.Write(&wave, binary.LittleEndian, int16(80*math.Sin(2*math.Pi*float64(index)/100)))
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		windows.NewLazySystemDLL("winmm.dll").NewProc("PlaySoundW").Call(uintptr(unsafe.Pointer(&wave.Bytes()[0])), 0, 6)
	}()
	count := 0
	for {
		select {
		case err := <-done:
			if count < 1500 {
				t.Fatalf("only %d samples · %v", count, err)
			}
			return
		case packet := <-packets:
			for _, sample := range packet.PCM {
				if math.Abs(sample) > .00001 {
					count++
				}
			}
			if count >= 1500 {
				cancel()
			}
		case <-time.After(8 * time.Second):
			t.Fatal("capture timed out")
		}
	}
}
