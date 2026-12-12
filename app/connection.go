package main

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"vicesub/internal/win"
)

func (view view) selectProcess(name string, pid uint32) {
	view.pid = pid
	view.edit(func(config *preferences) { config.Process = name })
	view.page.Set(home)
}

func (view view) picker(cx *core.Scope) core.Node {
	search := core.NewSignal(cx, "")
	processes := core.NewSignal(cx, &[]win.Process{})
	warning := core.NewSignal(cx, "")
	refresh := func() {
		all, err := win.Processes()
		if err != nil {
			warning.Set("无法读取进程列表 · " + err.Error())
			return
		}
		warning.Set("")
		processes.Set(&all)
	}
	refresh()
	filtered := core.NewMemo(cx, func() *[]win.Process {
		term := strings.ToLower(strings.TrimSpace(search.Get()))
		if term == "" {
			return processes.Get()
		}
		var result []win.Process
		for _, proc := range *processes.Get() {
			if strings.Contains(strings.ToLower(proc.Name), term) || strings.Contains(strconv.Itoa(int(proc.ID)), term) {
				result = append(result, proc)
			}
		}
		return &result
	})
	apply := func() {
		input := strings.TrimSpace(search.GetUntracked())
		if pid, err := strconv.ParseUint(input, 10, 32); err == nil {
			for _, proc := range *processes.GetUntracked() {
				if proc.ID == uint32(pid) {
					view.selectProcess(proc.Name, proc.ID)
					return
				}
			}
			warning.Set("没有找到这个 PID，请刷新列表或输入进程名。")
			return
		}
		name := filepath.Base(strings.Trim(input, "\""))
		if strings.Trim(name, ". ") == "" || strings.ContainsAny(name, `<>:"/\|?*`) || strings.EqualFold(name, ".exe") {
			warning.Set("请输入有效的游戏进程名，例如 vodka.exe。")
			return
		}
		if !strings.HasSuffix(strings.ToLower(name), ".exe") {
			name += ".exe"
		}
		view.selectProcess(name, 0)
	}
	field := view.field("process", "搜索进程", "输入进程名或 PID", search.Get, func(value string) {
		warning.Set("")
		search.Set(value)
	})
	field.OnSubmit = func(string) { apply() }
	current := view.card(row(icon(lucide.Gamepad2(), 26, view.accent),
		flexible(view.title("自动连接", 15), dynamic(func() string { return view.config.Get().Process }, 14, view.muted)),
		view.link("使用默认进程", lucide.RotateCcw(), func() { view.selectProcess(defaultProcess, 0) })),
		view.divider(), dynamic(func() string {
			status := view.status.Get()
			if status.PID != 0 || strings.Contains(status.Message, "重试") {
				return status.Message
			}
			return "选择已运行的游戏，或保存进程名，等待游戏启动。"
		}, 14, view.muted),
		row(field, view.primary("使用此进程", apply)),
		when(func() bool { return warning.Get() != "" }, func() core.Node { return dynamic(warning.Get, 13, view.warning) }))
	list := core.List{
		Viewport: core.ListViewportParent, EstimatedSize: 54,
		Count: func() int { return len(*filtered.Get()) },
		Key:   func(index int) any { return (*filtered.GetUntracked())[index].ID },
		Empty: centered(10, icon(lucide.Search(), 29, view.muted), text("没有匹配的进程", 15, view.muted)),
		Row: func(cx *core.Scope, cell core.ListRow) core.Node {
			item := func() win.Process {
				all := *filtered.Get()
				if index := cell.Index(); index >= 0 && index < len(all) {
					return all[index]
				}
				return win.Process{}
			}
			name := dynamic(func() string { return item().Name }, 14, view.ink)
			name.Style.NumberOfLines = 1
			entry := view.button("", func() {
				if proc := item(); proc.ID > 0 {
					view.selectProcess(proc.Name, proc.ID)
				}
			}, icon(lucide.AppWindow(), 17, view.muted), flexible(name),
				dynamic(func() string { return fmt.Sprintf("PID %d", item().ID) }, 13, view.muted),
				icon(lucide.ChevronRight(), 16, view.muted))
			entry.LabelFunc = func() string { return fmt.Sprintf("连接 %s · PID %d", item().Name, item().ID) }
			entry.Style.Background, entry.Style.Height, entry.Style.Gap = view.panel, core.Pt(50), 14
			return box(core.Style{Height: core.Pt(54)}, entry)
		},
	}
	return stack(14, current, row(view.title("运行中的进程", 17), gap(), view.link("刷新", lucide.RefreshCw(), refresh)), list)
}
