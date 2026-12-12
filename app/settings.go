package main

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"vicesub/internal/setup"
	"vicesub/internal/sub"
)

func size(bytes int64) string {
	if bytes >= 1<<30 {
		return fmt.Sprintf("%.2f GiB", float64(bytes)/(1<<30))
	}
	return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))
}

func (app *application) setupView(cx *core.Scope) core.Node {
	packs := []core.Node{row(title("字幕数据库", 18), gap(), dynamic(func() string {
		if version := app.plan.Get().Version; version != "" {
			return "最新发布 · " + version
		}
		return ""
	}, 13, muted), when(func() bool { return !app.busy.Get() }, func() core.Node {
		return action("检查更新", nil, func() { app.scan(checkLatest) })
	}))}
	for index, name := range []string{"电台与播客", "歌曲与歌词", "路人对白", "警用电台"} {
		packs = append(packs, divider(), row(text(name, 15, ink), gap(),
			dynamic(func() string {
				items := app.plan.Get().Items
				if len(items) <= index {
					return ""
				}
				item := items[index]
				current := item.Installed
				if current == "" {
					current = "本地库"
				}
				if !item.Pending() {
					return current
				}
				next := item.Version + "   ·   " + size(item.Bytes)
				if item.Update {
					return current + "  →  " + next
				}
				return next
			}, 14, muted), dynamic(func() string {
				items := app.plan.Get().Items
				if len(items) <= index {
					return "检查中"
				}
				if !items[index].Pending() {
					return "已就绪"
				}
				if items[index].Zip != "" {
					return "本地 ZIP"
				}
				if items[index].Update {
					return "待更新"
				}
				return "待下载"
			}, 14, accent)))
	}
	packs = append(packs, divider(), dynamic(func() string {
		plan := app.plan.Get()
		if len(plan.Items) == 0 {
			return "正在检测资源与所需空间…"
		}
		if !plan.Pending() {
			if plan.Version != "" {
				return "已是最新版本，可离线使用"
			}
			return "资源就绪，可离线使用"
		}
		return "待下载 " + size(plan.Download) + "     /     预计需要 " + size(plan.Space) + " 可用空间"
	}, 15, ink))
	options := []core.Node{}
	for source, name := range []string{"官方源", "国内镜像", "自定义镜像"} {
		options = append(options, action(name, func() bool { return app.config.Get().Source == source }, func() {
			app.edit(func(config *preferences) { config.Source = source })
		}))
	}
	controls := when(func() bool { return !app.busy.Get() }, func() core.Node {
		return column(row(action("导入 ZIP", nil, app.chooseZIP), action("选择数据库目录", nil, app.chooseDirectory),
			action("重新检测", nil, func() { app.scan(detectLocal) }), gap(),
			core.Show{When: func() bool { return !app.plan.Get().Pending() && app.plan.Get().Ready() }, Then: func(*core.Scope) core.Node {
				return primary("返回控制台", func() { app.page.Set(home) })
			}, Else: func(*core.Scope) core.Node {
				start := func() { app.scan(installResources) }
				return core.Show{When: func() bool { return strings.HasPrefix(app.notice.Get(), "安装未完成") }, Then: func(*core.Scope) core.Node { return primary("重试安装", start) }, Else: func(*core.Scope) core.Node {
					return core.Show{When: func() bool { return app.plan.Get().Ready() }, Then: func(*core.Scope) core.Node { return primary("安装更新", start) }, Else: func(*core.Scope) core.Node { return primary("一键安装", start) }}
				}}
			}}),
			when(func() bool {
				for _, item := range app.plan.Get().Items {
					if item.Update {
						return true
					}
				}
				return false
			}, func() core.Node {
				return row(text("更新时将暂停识别，完成后自动恢复", 13, muted), gap(), action("暂不更新", nil, func() {
					app.release = setup.Release{}
					clear(app.imports)
					app.scan(detectLocal)
				}))
			}),
			when(func() bool {
				for _, item := range app.plan.Get().Items {
					if item.Pending() && item.Zip != "" {
						return true
					}
				}
				return false
			}, func() core.Node {
				return row(text("优先使用本地原包", 13, muted), gap(), action("忽略本地 ZIP", nil, func() {
					for _, item := range app.plan.GetUntracked().Items {
						app.imports[item.ID] = ""
					}
					app.scan(detectLocal)
				}))
			}),
			when(func() bool { return app.config.Get().Directory != "" }, func() core.Node {
				return row(dynamic(func() string { return "检测目录 · " + app.config.Get().Directory }, 13, muted), gap(), action("移除选择", nil, func() {
					app.edit(func(config *preferences) { config.Directory = "" })
					app.scan(detectLocal)
				}))
			}))
	})
	progress := when(app.busy.Get, func() core.Node {
		return column(dynamic(app.notice.Get, 14, ink), row(box(core.Style{Height: core.Pt(6), FlexGrow: 1, Background: line, CornerRadius: 3}, core.View{StyleFunc: func() core.Style {
			return core.Style{Width: core.Pct(float32(app.progress.Get() * 100)), Height: core.Pt(6), Background: accent, CornerRadius: 3}
		}}), action("取消", nil, func() {
			if app.cancel != nil {
				app.cancel()
			}
		})))
	})
	return box(core.Style{Gap: 14}, card(packs...), card(row(options...),
		core.Show{When: func() bool { return app.config.Get().Source == 2 }, Then: func(*core.Scope) core.Node {
			return field("custom", "https://mirror.example.com/databases/", func() string { return app.config.Get().Custom }, func(value string) { app.edit(func(config *preferences) { config.Custom = value }) })
		}, Else: func(*core.Scope) core.Node {
			return dynamic(func() string {
				if app.config.Get().Source == 1 {
					return "ghfast.top · 第三方代理，请仅使用可信来源"
				}
				return "GitHub Releases · liusihang / Veyra-LocalizationPlus"
			}, 13, muted)
		}},
		controls, progress, when(func() bool { return !app.busy.Get() && app.notice.Get() != "" }, func() core.Node { return dynamic(app.notice.Get, 14, pink) }),
		dynamic(func() string { return "安装目录 · " + app.plan.Get().Root }, 12, muted)))
}

func sample(kind sub.Kind, language string) sub.Card {
	cues := [sub.Count]sub.Cue{
		{Source: "You're tuned in to Vice City.", Chinese: "这里是罪城电台。", Traditional: "這裡是罪城電台。"},
		{Source: "Welcome back to the show.", Chinese: "欢迎回到我们的节目。", Traditional: "歡迎回到我們的節目。"},
		{Source: "Follow the lights home", Chinese: "循着灯光回家", Traditional: "循著燈光回家"},
		{Source: "Hey, are you heading downtown?", Chinese: "嗨，你也去市中心吗？"},
		{Source: "Dispatch, copy that.", Chinese: "调度中心，收到。"},
	}
	result := sub.Card{Opacity: 1}
	result.Lines[1] = cues[kind].Text(language)
	if kind == sub.Music {
		result.Lines[0] = sub.Cue{Chinese: "海风渐起", Traditional: "海風漸起", Source: "Sea breeze rising"}.Text(language)
		result.Lines[2] = sub.Cue{Chinese: "黎明之前", Traditional: "黎明之前", Source: "Before the dawn"}.Text(language)
	}
	if kind == sub.Police {
		result.Lines[0] = sub.Cue{Chinese: "附近有巡逻车吗？", Source: "Any units nearby?"}.Text(language)
		result.Lines[2] = sub.Cue{Chinese: "我们正在路上。", Source: "We're on our way."}.Text(language)
		result.RowOpacity = [3]float64{1, 1, 1}
	}
	return result
}

func previewSkyline(draw *core.Drawing, bounds core.Size) {
	width, height := float32(bounds.Width), float32(bounds.Height)
	horizon, sun := height*.69, width*.36
	stop := func(offset float32, color uint32) core.GradientStop {
		return core.GradientStop{Offset: offset, Color: core.RGB(color)}
	}
	draw.SetFillGradient(core.CanvasLinear(0, 0, 0, horizon,
		stop(0, 0x36325f), stop(.45, 0xb26088), stop(.8, 0xff9279), stop(1, 0xffc28b))).FillRect(0, 0, width, horizon)
	draw.SetFillGradient(core.CanvasRadial(sun, horizon, 0, sun, horizon, height,
		stop(0, 0xffda90), core.GradientStop{Offset: 1, Color: core.RGBA(0xff9681, 0)})).FillRect(0, 0, width, horizon)
	draw.SetFillColor(core.RGB(0xffebaf)).BeginPath().Ellipse(sun, horizon-12, 37, 37).Fill()
	random := rand.New(rand.NewPCG(7, 19))
	for layer, shade := range []uint32{0x87486a, 0x462f56, 0x211f3b} {
		for left := float32(0); left < width; {
			span := 7 + random.Float32()*16
			rise := random.Float32() * (52 - float32(layer)*7)
			if left > sun-68 && left < sun+55 {
				rise *= .18
			} else if random.Float32() < .14 {
				rise *= 2
			}
			roof := horizon - rise - 3
			draw.SetFillColor(core.RGB(shade)).FillRect(left, roof, span, horizon-roof)
			if rise > 30 {
				draw.FillRect(left+span*.22, roof-5, span*.56, 5)
				draw.SetFillColor(core.RGBA(0xffce9c, .67))
				for floor := roof + 4; floor < horizon; floor += 4 {
					if random.Float32() < .55 {
						draw.FillRect(left+2, floor, (span-4)*random.Float32(), 1)
					}
				}
			}
			left += span + random.Float32()*4
		}
	}
	draw.SetFillGradient(core.CanvasLinear(0, horizon, 0, height,
		stop(0, 0x82456a), stop(.34, 0x47345b), stop(1, 0x161830))).FillRect(0, horizon, width, height-horizon)
	for range 130 {
		depth := random.Float32()
		draw.SetFillColor(core.RGBA(0xffb99b, .15)).FillRect(random.Float32()*width, horizon+depth*(height-horizon), random.Float32()*26, .75)
		draw.SetFillColor(core.RGBA(0xffca8e, .68*(1-depth))).FillRect(sun-28+random.Float32()*40, horizon+depth*(height-horizon), random.Float32()*22, 1)
	}
}

func (app *application) settings(cx *core.Scope) core.Node {
	var tabs []core.Node
	previews := []core.Node{core.Canvas{Style: core.Style{FlexGrow: 1}, Draw: previewSkyline}}
	for index, name := range sub.Names {
		kind := sub.Kind(index)
		tabs = append(tabs, action(name, func() bool { return app.kind.Get() == kind }, func() { app.kind.Set(kind) }))
		previews = append(previews, when(func() bool { return app.kind.Get() == kind }, func() core.Node {
			style := func() sub.Style { return app.config.Get().Styles[kind] }
			return subtitle(kind, style, func() sub.Card { return sample(kind, style().Language) }, .55)
		}))
	}
	style := func() sub.Style { return app.config.Get().Styles[app.kind.Get()] }
	edit := func(fn func(*sub.Style)) { app.edit(func(config *preferences) { fn(&config.Styles[app.kind.Get()]) }) }
	languages := []core.Node{text("语言", 14, muted)}
	for _, name := range []string{"简中", "原文", "双语", "繁中", "繁双语"} {
		button := action(name, func() bool { return style().Language == name }, func() { edit(func(style *sub.Style) { style.Language = name }) })
		if strings.HasPrefix(name, "繁") {
			languages = append(languages, when(func() bool { return app.kind.Get() <= sub.Music }, func() core.Node { return button }))
		} else {
			languages = append(languages, button)
		}
	}
	colors := []core.Node{text("颜色", 14, muted)}
	for _, hex := range []string{"#FFFFFF", "#73F2D0", "#FFD580", "#FF91BC", "#9BBEFF", "#D9B1FF"} {
		button := action(hex, nil, func() { edit(func(style *sub.Style) { style.Color = hex }) })
		button.Children = nil
		button.StyleFunc = func() core.Style {
			color := panel
			if style().Color == hex {
				color = ink
			}
			return core.Style{Width: core.Pt(26), Height: core.Pt(26), CornerRadius: 13, Background: tint(hex), BorderColor: color, BorderWidth: 2, Cursor: core.CursorPointer}
		}
		colors = append(colors, button)
	}
	colors = append(colors, gap(), dynamic(func() string { return style().Color }, 14, ink), action("屏幕取色", nil, func() {
		cx.PickScreenColor(func(color core.Color, ok bool) {
			if ok {
				edit(func(style *sub.Style) { style.Color = fmt.Sprintf("#%06X", uint32(color)>>8) })
			}
		})
	}))
	slider := func(label, unit string, low, high, step float64, get func(*sub.Style) *int) core.View {
		read := func() int { config := style(); return *get(&config) }
		return row(box(core.Style{Width: core.Pt(68)}, text(label, 14, muted)),
			ui.Slider{Label: label, Min: low, Max: high, Step: step, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}, Value: func() float64 { return float64(read()) },
				OnChange: func(value float64) { edit(func(style *sub.Style) { *get(style) = int(value) }) }},
			box(core.Style{Width: core.Pt(80), AlignItems: core.AlignEnd}, dynamic(func() string { return strconv.Itoa(read()) + unit }, 14, ink)))
	}
	preview := box(core.Style{Height: core.Pt(202), CornerRadius: 14, Overflow: core.Hidden}, previews...)
	controls := card(row(languages...), row(colors...), divider(),
		slider("字号", " pt", 14, 48, 1, func(style *sub.Style) *int { return &style.Size }),
		slider("水平位置", "%", 12, 88, 1, func(style *sub.Style) *int { return &style.Left }),
		slider("垂直位置", "%", 6, 94, 1, func(style *sub.Style) *int { return &style.Top }),
		slider("时间偏移", " ms", -2000, 2000, 25, func(style *sub.Style) *int { return &style.Offset }),
		when(func() bool { return app.kind.Get() == sub.Police }, func() core.Node {
			return slider("额外停留", " 秒", 0, 20, 1, func(style *sub.Style) *int { return &style.ExtraSeconds })
		}),
		row(dynamic(func() string {
			if app.kind.Get() == sub.Police {
				return "按字数预留 3–8 秒，再加额外停留时间。新消息会为最近三条续时。"
			}
			return "正值延后，负值提前。修改自动保存。"
		}, 13, muted), gap(), action("恢复当前默认", nil, func() {
			edit(func(style *sub.Style) { *style = sub.Defaults()[app.kind.Get()] })
		})))
	controls.Style.Gap = 10
	return box(core.Style{Gap: 14}, row(tabs...), preview, controls)
}
