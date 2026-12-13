package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"vicesub/internal/setup"
)

const (
	officialSource = iota
	proxySource
	customSource
	firstExtraSource
)

var extraMirrors = [...]string{"gh-proxy.com", "ghproxy.imciel.com", "fastgit.cc"}

const sourceCount = firstExtraSource + len(extraMirrors)

func (config preferences) sourceURL(release setup.Release) string {
	if config.Source == customSource {
		return strings.TrimSpace(config.Custom)
	}
	if config.Source >= firstExtraSource && config.Source < sourceCount {
		return "https://" + extraMirrors[config.Source-firstExtraSource] + "/" + release.Base(false)
	}
	return release.Base(config.Source == proxySource)
}

func (config preferences) sourceNames() [sourceCount]string {
	names := [sourceCount]string{"官方源 · GitHub", "国内镜像 · ghfast.top", strings.TrimSpace(config.Custom)}
	for index, host := range extraMirrors {
		names[firstExtraSource+index] = "国内镜像 · " + host
	}
	return names
}

type speedResult struct {
	name, status string
	rate         float64
}

type sourcePicker struct {
	view
	scope   *core.Scope
	open    *core.Signal[bool]
	query   *core.Signal[string]
	speeds  *core.Signal[[sourceCount]speedResult]
	running *core.Signal[bool]
	cancel  context.CancelFunc
}

func (view view) newSourcePicker(cx *core.Scope) *sourcePicker {
	picker := &sourcePicker{view: view, scope: cx, open: core.NewSignal(cx, false), query: core.NewSignal(cx, ""),
		speeds: core.NewSignal(cx, [sourceCount]speedResult{}), running: core.NewSignal(cx, false)}
	cx.Effect(func() {
		if picker.busy() {
			picker.open.Set(false)
			picker.resetTest()
		}
	})
	cx.Cleanup(picker.stopTest)
	return picker
}

func (picker *sourcePicker) stopTest() {
	if picker.cancel != nil {
		picker.cancel()
		picker.cancel = nil
	}
}

func (picker *sourcePicker) resetTest() {
	picker.stopTest()
	picker.running.Set(false)
	picker.speeds.Set([sourceCount]speedResult{})
}

func (picker *sourcePicker) testAll() {
	if picker.running.GetUntracked() {
		picker.resetTest()
		return
	}
	picker.commitQuery()
	picker.open.Set(true)
	config := picker.config.GetUntracked()
	release := picker.release
	file := release.Packages()[0].Name
	for _, item := range picker.plan.GetUntracked().Items {
		if item.Pending() && item.Zip == "" {
			file = item.Name
			break
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	picker.cancel = cancel
	picker.running.Set(true)
	var results [sourceCount]speedResult
	remaining := 0
	for index, name := range config.sourceNames() {
		config.Source = index
		address := config.sourceURL(release)
		if !setup.ValidSource(address) {
			continue
		}
		remaining++
		results[index] = speedResult{name: name, status: "测速中…"}
		go func() {
			rate, err := picker.measure(ctx, address, file)
			picker.scope.Post(func() {
				if ctx.Err() != nil {
					return
				}
				result := speedResult{name: name, rate: rate}
				switch {
				case errors.Is(err, context.DeadlineExceeded):
					result.status = "超时"
				case err != nil:
					result.status = "不可用"
				case rate < 1<<20:
					result.status = fmt.Sprintf("%.0f KiB/s", rate/1024)
				default:
					result.status = fmt.Sprintf("%.1f MiB/s", rate/(1<<20))
				}
				results[index] = result
				picker.speeds.Set(results)
				remaining--
				if remaining == 0 {
					picker.running.Set(false)
					picker.stopTest()
				}
			})
		}()
	}
	picker.speeds.Set(results)
}

func (picker *sourcePicker) speed(name string) core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		var fastest float64
		var result speedResult
		names := picker.config.Get().sourceNames()
		for index, current := range picker.speeds.Get() {
			if current.name != names[index] {
				continue
			}
			fastest = max(fastest, current.rate)
			if current.name == name {
				result = current
			}
		}
		if result.status == "" {
			return nil
		}
		if result.rate == fastest && fastest > 0 && !picker.running.Get() {
			return strong("最快  "+result.status, 12, picker.good)
		}
		return text(result.status, 12, picker.muted)
	})
}

func (picker *sourcePicker) invalid() bool {
	query := strings.ToLower(strings.TrimSpace(picker.query.Get()))
	if query == "" || setup.ValidSource(picker.query.Get()) {
		return false
	}
	for _, name := range picker.config.Get().sourceNames() {
		if strings.Contains(strings.ToLower(name), query) {
			return false
		}
	}
	return true
}

func (picker *sourcePicker) selectName(name string) {
	picker.query.Set("")
	picker.edit(func(config *preferences) {
		for index, title := range config.sourceNames() {
			if index != customSource && title == name {
				config.Source = index
				return
			}
		}
		config.Source, config.Custom = customSource, strings.TrimSpace(name)
	})
}

func (picker *sourcePicker) commitQuery() {
	if query := picker.query.GetUntracked(); setup.ValidSource(query) {
		picker.selectName(query)
	} else if !picker.invalid() {
		picker.query.Set("")
	}
}

func (picker *sourcePicker) items() []base.SelectItem {
	var items []base.SelectItem
	names := picker.config.Get().sourceNames()
	query := picker.query.Get()
	if setup.ValidSource(query) {
		names[customSource] = query
	}
	for index, name := range names {
		if index != customSource {
			items = append(items, base.SelectItem{Title: name, Value: name})
		}
	}
	if name := names[customSource]; setup.ValidSource(name) {
		items = append(items, base.SelectItem{Title: name, Value: name})
	}
	if !picker.open.Get() && picker.invalid() {
		items = append(items, base.SelectItem{Title: query, Value: query, Disabled: true})
	}
	return items
}

func (picker *sourcePicker) control() core.Node {
	selected := func() string {
		if picker.invalid() {
			return picker.query.Get()
		}
		config := picker.config.Get()
		return config.sourceNames()[config.Source]
	}
	hint := core.Dynamic(func(*core.Scope) core.Node {
		if picker.open.Get() || picker.invalid() {
			return nil
		}
		source := picker.config.Get().Source
		if source != customSource && picker.speeds.Get()[source].status == "" {
			return text("可输入镜像地址", 12, picker.muted)
		}
		return picker.speed(selected())
	})
	combo := base.Combobox{
		Label: "下载源", Placeholder: "选择或输入镜像地址", Items: picker.items,
		Value: func() []string { return []string{selected()} }, Disabled: picker.busy, Invalid: picker.invalid,
		Query: func() *string {
			query := picker.query.Get()
			return &query
		},
		Open: picker.open.Get, OnOpenChange: func(open bool, reason base.Reason) {
			if reason == base.ReasonCancel || open && reason == base.ReasonTriggerPress {
				picker.query.Set("")
			} else if !open {
				picker.commitQuery()
			}
			picker.open.Set(open)
		},
		OnQueryChange: func(query string) { picker.query.Set(query) },
		OnChange:      func(values []string) { picker.selectName(values[0]) },
		Field: func(input core.Input) core.Node {
			input.TestID = "source"
			return input
		},
		Style: core.Style{AlignItems: core.AlignCenter, Background: picker.inset, CornerRadius: 10, BorderWidth: 1, BorderColor: picker.inset,
			FocusWithin: &core.Style{BorderColor: picker.accent}, AriaInvalid: &core.Style{BorderColor: picker.warning}},
		InputStyle: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Padding: core.Symmetric(9, 12), Color: picker.ink,
			FontSize: 14, CaretColor: picker.accent, PlaceholderColor: picker.muted},
		TriggerButton: row(hint, icon(lucide.ChevronDown(), 16, picker.muted)), TriggerButtonStyle: core.Style{Padding: core.All(10)},
		Placement: core.PlaceTop, Offset: 5, Margin: 12,
		PopupStyle: core.Style{Background: picker.panel, BorderWidth: 1, BorderColor: picker.line, CornerRadius: 13,
			Padding: core.All(5), Shadows: shadow(22, 6, core.RGBA(0x08070c, .22))},
		ItemStyle: core.Style{Height: core.Pt(38), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, 9), CornerRadius: 8,
			Selected: &core.Style{Background: picker.active}, Focus: &core.Style{Background: picker.inset}},
		RenderItem: func(entry base.SelectEntry) core.Node {
			label := text(entry.Title, 13, picker.ink)
			label.MaxLines, label.EllipsizeMode = 1, core.EllipsizeMiddle
			return row(flexible(label), picker.speed(entry.Value), when(func() bool { return selected() == entry.Value },
				func() core.Node { return icon(lucide.Check(), 16, picker.accent) }))
		},
		Empty:       text("请输入完整的 HTTP 或 HTTPS 地址", 12, picker.warning),
		Footer:      text("可直接粘贴镜像目录地址，请只使用可信来源。", 12, picker.muted),
		FooterStyle: core.Style{Padding: core.Symmetric(8, 9)},
	}
	test := picker.link("全部测速", lucide.Gauge(), picker.testAll)
	test.Disabled = func() bool { return picker.busy() || picker.invalid() }
	return row(strong("下载源", 14, picker.ink), flexible(combo),
		choose(picker.running.Get, func() core.Node { return picker.link("停止测速", nil, picker.testAll) },
			func() core.Node { return test }))
}
