package win

import (
	"os"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Process struct {
	ID   uint32
	Name string
}

func Processes() ([]Process, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var result []Process
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ProcessID > 4 && entry.ProcessID != uint32(os.Getpid()) {
			result = append(result, Process{entry.ProcessID, windows.UTF16ToString(entry.ExeFile[:])})
		}
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return nil, err
	}
	sort.Slice(result, func(left, right int) bool {
		return strings.ToLower(result[left].Name) < strings.ToLower(result[right].Name)
	})
	return result, nil
}

func ProcessAlive(pid uint32) (bool, bool) {
	if pid == 0 {
		return false, true
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		if err == windows.ERROR_ACCESS_DENIED {
			return false, false
		}
		return false, true
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return false, false
	}
	return code == 259, true
}

func Find(all []Process, target Process) Process {
	return find(all, target, func(pid uint32) Area { return Locate(pid, true) })
}

func find(all []Process, target Process, window func(uint32) Area) Process {
	var matches []Process
	for _, proc := range all {
		if strings.EqualFold(proc.Name, target.Name) {
			if proc.ID == target.ID {
				return proc
			}
			matches = append(matches, proc)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	var best Process
	var largest int64
	for _, proc := range matches {
		area := window(proc.ID)
		size := int64(area.Width) * int64(area.Height)
		if best.ID == 0 || size > largest || size == largest && proc.ID < best.ID {
			best, largest = proc, size
		}
	}
	return best
}

var user32 = windows.NewLazySystemDLL("user32.dll")
var getClient = user32.NewProc("GetClientRect")
var toScreen = user32.NewProc("ClientToScreen")
var iconic = user32.NewProc("IsIconic")
var setWindowPos = user32.NewProc("SetWindowPos")

type Area struct {
	Left, Top, Width, Height int32
}

type search struct {
	id     uint32
	area   Area
	handle windows.HWND
}

var enumerate = windows.NewCallback(func(handle windows.HWND, result *search) uintptr {
	if !windows.IsWindowVisible(handle) {
		return 1
	}
	var pid uint32
	windows.GetWindowThreadProcessId(handle, &pid)
	if pid != result.id {
		return 1
	}
	if minimized, _, _ := iconic.Call(uintptr(handle)); minimized != 0 {
		return 1
	}
	var rect windows.Rect
	if ok, _, _ := getClient.Call(uintptr(handle), uintptr(unsafe.Pointer(&rect))); ok == 0 {
		return 1
	}
	if rect.Right*rect.Bottom <= result.area.Width*result.area.Height {
		return 1
	}
	if ok, _, _ := toScreen.Call(uintptr(handle), uintptr(unsafe.Pointer(&rect))); ok != 0 {
		result.area = Area{rect.Left, rect.Top, rect.Right, rect.Bottom}
		result.handle = handle
	}
	return 1
})

func gameWindow(pid uint32) search {
	result := search{id: pid}
	windows.EnumWindows(enumerate, unsafe.Pointer(&result))
	return result
}

func RaiseGame(pid uint32) {
	const noSize, noMove, noActivate, asyncWindowPos = 1, 2, 0x10, 0x4000
	if handle := gameWindow(pid).handle; handle != 0 {
		setWindowPos.Call(uintptr(handle), 0, 0, 0, 0, 0, noSize|noMove|noActivate|asyncWindowPos)
	}
}

func Locate(pid uint32, background bool) Area {
	if !background {
		var foreground uint32
		windows.GetWindowThreadProcessId(windows.GetForegroundWindow(), &foreground)
		if foreground != pid {
			return Area{}
		}
	}
	return gameWindow(pid).area
}
