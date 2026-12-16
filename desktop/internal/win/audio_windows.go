package win

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var activate = windows.NewLazySystemDLL("mmdevapi.dll").NewProc("ActivateAudioInterfaceAsync")
var clientIID, _ = windows.GUIDFromString("{1CB9AD4C-DBFA-4C32-B178-C2F568A703B2}")
var captureIID, _ = windows.GUIDFromString("{C8ADBD64-E71E-48A0-A4DE-185C395CD317}")
var handlerIID, _ = windows.GUIDFromString("{41D949AB-9862-444A-80F6-C261334DA5EB}")
var agileIID, _ = windows.GUIDFromString("{94EA2B94-E9CC-49E0-C0FF-EE64CA8F5B90}")
var unknownIID, _ = windows.GUIDFromString("{00000000-0000-0000-C000-000000000046}")

type object struct{ table *[15]uintptr }

//go:uintptrescapes
func (obj *object) call(method int, args ...uintptr) uintptr {
	result, _, _ := syscall.SyscallN(obj.table[method], append([]uintptr{uintptr(unsafe.Pointer(obj))}, args...)...)
	return result
}

func check(operation string, result uintptr) error {
	if int32(result) < 0 {
		return fmt.Errorf("%s · HRESULT 0x%08X", operation, uint32(result))
	}
	return nil
}

type completion struct {
	table  *[4]uintptr
	refs   atomic.Int32
	pin    runtime.Pinner
	done   chan struct{}
	client *object
	err    error
}

var pendingActivations sync.Map

func newCompletion() *completion {
	handler := &completion{table: &callbacks, done: make(chan struct{})}
	handler.refs.Store(1)
	handler.pin.Pin(handler)
	pendingActivations.Store(handler, struct{}{})
	return handler
}

func release(handler *completion) uintptr {
	left := handler.refs.Add(-1)
	if left == 0 {
		if handler.client != nil {
			handler.client.call(2)
		}
		handler.pin.Unpin()
		pendingActivations.Delete(handler)
	}
	return uintptr(left)
}

var callbacks = [4]uintptr{
	windows.NewCallback(func(handler *completion, iid *windows.GUID, out **completion) uintptr {
		if *iid != handlerIID && *iid != agileIID && *iid != unknownIID {
			*out = nil
			return 0x80004002
		}
		*out = handler
		handler.refs.Add(1)
		return 0
	}),
	windows.NewCallback(func(handler *completion) uintptr { return uintptr(handler.refs.Add(1)) }),
	windows.NewCallback(release),
	windows.NewCallback(func(handler *completion, operation *object) uintptr {
		var status uint32
		var unknown *object
		handler.err = check("获取进程音频", operation.call(3, uintptr(unsafe.Pointer(&status)), uintptr(unsafe.Pointer(&unknown))))
		if handler.err == nil {
			handler.err = check("激活采集", uintptr(status))
		}
		if unknown != nil {
			if handler.err == nil {
				handler.err = check("IAudioClient", unknown.call(0, uintptr(unsafe.Pointer(&clientIID)), uintptr(unsafe.Pointer(&handler.client))))
			}
			unknown.call(2)
		}
		close(handler.done)
		return 0
	}),
}

func (handler *completion) wait(ctx context.Context) (*object, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-handler.done:
		if handler.err != nil {
			return nil, handler.err
		}
		if handler.client == nil {
			return nil, fmt.Errorf("进程音频不可用")
		}
		client := handler.client
		handler.client = nil
		return client, nil
	}
}

func connect(ctx context.Context, pid uint32) (*object, error) {
	device, _ := windows.UTF16PtrFromString(`VAD\Process_Loopback`)
	params := [3]uint32{1, pid, 0}
	prop := struct {
		Variant, Size uint64
		Blob          unsafe.Pointer
	}{65, uint64(unsafe.Sizeof(params)), unsafe.Pointer(&params)}
	handler := newCompletion()
	defer release(handler)
	var operation *object
	result, _, _ := activate.Call(uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(&clientIID)), uintptr(unsafe.Pointer(&prop)), uintptr(unsafe.Pointer(handler)), uintptr(unsafe.Pointer(&operation)))
	if err := check("请检查系统是否支持进程音频", result); err != nil {
		return nil, err
	}
	defer operation.call(2)
	return handler.wait(ctx)
}

var downsamplerTaps [64]float64

func init() {
	for index := range downsamplerTaps {
		phase := float64(index) - 31.5
		downsamplerTaps[index] = math.Sin(.234*math.Pi*phase) / (math.Pi * phase) * (.5 - .5*math.Cos(2*math.Pi*float64(index)/63))
	}
}

type converter struct {
	mid, side [64]float64
	pos       int
}

func downsampler() *converter {
	return new(converter)
}

func (filter *converter) reset() {
	*filter = converter{}
}

func (filter *converter) stereo(data []int16, frames int) ([]float64, []float64) {
	count := (filter.pos&3 + frames) / 4
	samples := make([]float64, 2*count)
	mid, side := samples[:count:count], samples[count:]
	out := 0
	for frame := 0; frame < frames; frame++ {
		var left, right float64
		if data != nil {
			left, right = float64(data[frame*2]), float64(data[frame*2+1])
		}
		filter.mid[filter.pos] = (left + right) / 65536
		filter.side[filter.pos] = (left - right) / 65536
		filter.pos = (filter.pos + 1) & 63
		if filter.pos&3 == 0 {
			var sum, difference float64
			for index, tap := range downsamplerTaps {
				pos := (filter.pos + index) & 63
				sum += tap * filter.mid[pos]
				difference += tap * filter.side[pos]
			}
			mid[out], side[out] = sum, difference
			out++
		}
	}
	return mid, side
}

type Packet struct {
	Time      time.Time
	PCM, Side []float64
	Gap       bool
}

func Capture(ctx context.Context, pid uint32, output chan<- Packet) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const rpcEChangedMode = syscall.Errno(0x80010106)
	if err := windows.CoInitializeEx(0, 0); err != nil && err != syscall.Errno(1) {
		if err != rpcEChangedMode {
			return err
		}
	} else {
		defer windows.CoUninitialize()
	}
	client, err := connect(ctx, pid)
	if err != nil {
		return err
	}
	defer client.call(2)
	format := struct {
		Tag, Channels      uint16
		Rate, Bytes        uint32
		Align, Bits, Extra uint16
	}{1, 2, 44100, 176400, 4, 16, 0}
	if err = check("初始化音频", client.call(3, 0, 0x80060000, 0, 0, uintptr(unsafe.Pointer(&format)), 0)); err != nil {
		return err
	}
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(event)
	if err = check("监听音频", client.call(13, uintptr(event))); err != nil {
		return err
	}
	var capture *object
	if err = check("采集服务", client.call(14, uintptr(unsafe.Pointer(&captureIID)), uintptr(unsafe.Pointer(&capture)))); err != nil {
		return err
	}
	defer capture.call(2)
	if err = check("启动采集", client.call(10)); err != nil {
		return err
	}
	defer client.call(11)
	filter := downsampler()
	dropped := false
	for ctx.Err() == nil {
		if _, err = windows.WaitForSingleObject(event, 50); err != nil {
			return err
		}
		for ctx.Err() == nil {
			var frames, flags uint32
			if err = check("读取音频", capture.call(5, uintptr(unsafe.Pointer(&frames)))); err != nil {
				return err
			}
			if frames == 0 {
				break
			}
			var ptr *int16
			if err = check("获取音频帧", capture.call(3, uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)), 0, 0)); err != nil {
				return err
			}
			var samples []int16
			if flags&2 == 0 && ptr != nil {
				samples = unsafe.Slice(ptr, int(frames)*2)
			}
			packet := Packet{Time: time.Now(), Gap: dropped || flags&1 != 0}
			if packet.Gap {
				filter.reset()
			}
			packet.PCM, packet.Side = filter.stereo(samples, int(frames))
			if err = check("释放音频帧", capture.call(4, uintptr(frames))); err != nil {
				return err
			}
			select {
			case output <- packet:
				dropped = false
			default:
				dropped = true
			}
		}
	}
	return ctx.Err()
}
