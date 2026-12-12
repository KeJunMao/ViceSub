package win

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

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
