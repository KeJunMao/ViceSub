package main

import (
	"fmt"
	"path/filepath"
	"slices"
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

func (view view) processPresets() core.Node {
	var buttons []core.Node
	for _, name := range []string{defaultProcess, "larp.exe", "victory.exe", "darner.exe", "xsemu.exe"} {
		selected := func() bool { return strings.EqualFold(view.config.Get().Process, name) }
		button := view.option(name, selected, func() { view.selectProcess(name, 0) })
		button.Label = "自动连接 " + name
		button.Style.Padding = core.Symmetric(9, 2)
		button.Style.Background = view.panel
		button.Style.Hover = &core.Style{Background: view.inset}
		button.Style.Selected = &core.Style{Background: view.active, Shadows: []core.BoxShadow{core.Ring(1, view.fill.Faded(.6))}}
		buttons = append(buttons, button)
	}
	presets := row(buttons...)
	presets.Style.Gap = 7
	return stack(8, strong("常用进程", 14, view.ink), presets)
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
		target, pid := view.config.GetUntracked().Process, view.status.GetUntracked().PID
		priority := func(proc win.Process) int {
			if proc.ID == pid {
				return 0
			}
			if strings.EqualFold(proc.Name, target) {
				return 1
			}
			return 2
		}
		slices.SortStableFunc(all, func(left, right win.Process) int { return priority(left) - priority(right) })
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
		if input == "" {
			return
		}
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
	field := view.field("process", "搜索进程", "搜索进程名或 PID", search.Get, func(value string) {
		warning.Set("")
		search.Set(value)
	})
	field.OnSubmit = func(string) { apply() }
	field.Style.Background = view.panel
	target := dynamic(func() string { return view.config.Get().Process }, 16, view.ink)
	target.TestID = "connection-target"
	target.MaxLines, target.Style.FontWeight = 1, core.FontWeightSemibold
	status := dynamic(func() string {
		state := view.status.Get()
		switch {
		case view.paused.Get():
			return "已暂停识别"
		case state.PID != 0 || strings.Contains(state.Message, "重试"):
			return state.Message
		default:
			return "游戏启动后自动连接"
		}
	}, 13, view.muted)
	status.MaxLines = 2
	badge := box(core.Style{Padding: core.All(11), CornerRadius: 14, Background: view.active},
		icon(lucide.Gamepad2(), 24, view.accent))
	current := view.card(row(badge, flexible(target, status),
		when(func() bool { return !strings.EqualFold(view.config.Get().Process, defaultProcess) }, func() core.Node {
			return view.link("使用默认进程", lucide.RotateCcw(), func() { view.selectProcess(defaultProcess, 0) })
		})))
	current.Style.Padding = core.All(15)
	searchBar := row(field, when(func() bool { return strings.TrimSpace(search.Get()) != "" }, func() core.Node {
		return view.primary("使用此进程", apply)
	}))
	refreshButton := view.tool("刷新", lucide.RefreshCw(), refresh)
	refreshButton.Tooltip = text("刷新进程列表", 12, view.ink)
	heading := row(strong("运行中的进程", 14, view.ink),
		dynamic(func() string { return strconv.Itoa(len(*filtered.Get())) }, 13, view.muted), gap(), refreshButton)
	heading.Style.Gap = 6
	empty := centered(10, icon(lucide.SearchX(), 28, view.muted), strong("没有匹配的进程", 15, view.ink),
		dynamic(func() string {
			if _, err := strconv.ParseUint(strings.TrimSpace(search.Get()), 10, 32); err == nil {
				return "请检查 PID，或刷新列表"
			}
			return "可以先保存进程名，游戏启动后自动连接"
		}, 13, view.muted))
	empty.Style.JustifyContent, empty.Style.FlexGrow = core.JustifyCenter, 1
	list := core.List{
		TestID: "process-list", EstimatedSize: 48,
		Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
		Count: func() int { return len(*filtered.Get()) },
		Key:   func(index int) any { return (*filtered.GetUntracked())[index].ID },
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
				choose(func() bool { return item().ID != 0 && item().ID == view.status.Get().PID },
					func() core.Node { return icon(lucide.CircleCheck(), 16, view.good) },
					func() core.Node { return icon(lucide.ChevronRight(), 16, view.muted) }))
			entry.LabelFunc = func() string { return fmt.Sprintf("连接 %s · PID %d", item().Name, item().ID) }
			entry.Style.Background, entry.Style.Height, entry.Style.Gap = view.panel, core.Pt(48), 12
			entry.Style.Hover = &core.Style{Background: view.inset}
			return entry
		},
	}
	results := flexible(choose(func() bool { return len(*filtered.Get()) > 0 },
		func() core.Node { return list }, func() core.Node { return empty }))
	results.Style.Background, results.Style.CornerRadius, results.Style.Overflow = view.panel, 16, core.Hidden
	results.Style.Padding = core.All(5)
	return core.View{StyleFunc: func() core.Style {
		return core.Style{Height: core.Pt(min(534, cx.Env().Window().Height-150)), Gap: 12}
	}, Children: []core.Node{current, view.processPresets(), searchBar,
		when(func() bool { return warning.Get() != "" }, func() core.Node { return dynamic(warning.Get, 13, view.warning) }),
		heading, results}}
}
