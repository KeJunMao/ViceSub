package main

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"vicesub/internal/sub"
)

func (app *application) layout() core.Node {
	return core.Show{
		When: func() bool { return app.config.Get().Night && app.page.Get() < welcome },
		Then: func(cx *core.Scope) core.Node { return (view{app, midnight}).root(cx) },
		Else: func(cx *core.Scope) core.Node { return (view{app, daylight}).root(cx) },
	}
}

func (view view) root(cx *core.Scope) core.Node {
	view.theme(cx)
	pages := []core.Node{core.Show{When: func() bool { return view.page.Get() < welcome }, Then: view.workspace}}
	for index, render := range []func(*core.Scope) core.Node{view.welcome, view.languageStep, view.prepare, view.ready} {
		pages = append(pages, core.Show{When: func() bool { return view.page.Get() == welcome+index }, Then: render})
	}
	pages = append(pages, when(func() bool { return view.saveError.Get() != "" }, func() core.Node {
		return box(core.Style{Padding: core.Symmetric(10, 20), Background: view.active}, dynamic(view.saveError.Get, 13, view.accent))
	}))
	return box(core.Style{FlexGrow: 1, Background: view.pageBG, Color: view.ink}, pages...)
}

func (view view) welcome(cx *core.Scope) core.Node {
	start := view.primary("开始设置", func() { view.page.Set(language) })
	start.Children = append(start.Children, icon(lucide.ArrowRight(), 17, white))
	start.Style.Width, start.Style.Height, start.Style.CornerRadius = core.Pt(232), core.Pt(46), 14
	start.AutoFocus = true
	later := view.link("稍后设置", nil, view.finishSetup)
	if view.config.GetUntracked().Onboarded {
		later = view.link("返回画布", nil, view.finishSetup)
	}
	art := box(core.Style{Width: core.Pct(100), Height: core.Pct(43), Overflow: core.Hidden}, scenery())
	badge := box(core.Style{Margin: core.Edges{Top: -52}, Background: view.panel, Padding: core.All(5),
		CornerRadius: 26, Shadows: shadow(22, 6, view.shadow)}, mark(82))
	intro := centered(12, view.title("欢迎使用 ViceSub", 35),
		text("为 GTA VI 的电台、歌曲和街头对白配上实时字幕。", 16, view.muted))
	body := box(core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, Animated: view.entrance(cx)}, badge,
		gap(), intro, gap(), centered(6, start, later), gap(),
		row(icon(lucide.ShieldCheck(), 15, view.muted), text("仅在本机识别音频，不录音、不上传", 12, view.muted)),
		box(core.Style{Height: core.Pt(22)}))
	return box(core.Style{FlexGrow: 1, Background: view.panel}, art, body)
}

func (view view) setupPage(cx *core.Scope, children ...core.Node) core.Node {
	content := box(core.Style{Width: core.Pct(100), MaxWidth: core.Pt(616), Gap: 18, Animated: view.entrance(cx)}, children...)
	return core.Scroll{Style: core.Style{FlexGrow: 1}, Children: []core.Node{core.View{StyleFunc: func() core.Style {
		return core.Style{MinHeight: core.Pt(cx.Env().Window().Height), AlignItems: core.AlignCenter,
			JustifyContent: core.JustifyCenter, Padding: core.All(24)}
	}, Children: []core.Node{content}}}}
}

func (view view) setupHeader(previous int) core.Node {
	back := view.link("上一步", lucide.ChevronLeft(), func() { view.page.Set(previous) })
	back.Disabled = view.busy
	later := choose(func() bool { return view.task.Get() == installResources }, func() core.Node {
		return view.link("后台安装，先去画布", lucide.ArrowRight(), view.finishSetup)
	}, func() core.Node {
		label := "稍后设置"
		if view.config.GetUntracked().Onboarded {
			label = "返回画布"
		}
		return view.link(label, nil, view.finishSetup)
	})
	return row(back, gap(), mark(34), gap(), later)
}

func (view view) prepare(cx *core.Scope) core.Node {
	summary := dynamic(view.spaceSummary, 14, view.muted)
	summary.Style.TextAlign = core.TextAlignCenter
	heading := centered(7, view.title("准备字幕资源", 29), summary)
	packs := view.card(view.packageList())
	packs.Style.Padding = core.Symmetric(4, 18)
	return view.setupPage(cx, view.setupHeader(language), heading, packs,
		choose(view.busy, view.progressView, func() core.Node {
			return stack(12, view.noticeView(), view.sourceOptions(), view.localOptions(),
				row(view.action("导入 ZIP", lucide.FileArchive(), view.chooseZIP),
					view.action("选择数据库目录", lucide.FolderOpen(), view.chooseDirectory), gap(), view.installButton()))
		}))
}

func (view view) languageStep(cx *core.Scope) core.Node {
	if view.setupLanguage == "" {
		view.setupLanguage = "双语"
		if view.config.GetUntracked().Onboarded {
			view.setupLanguage = view.config.GetUntracked().Styles[sub.Radio].Language
		}
	}
	selected := core.NewSignal(cx, view.setupLanguage)
	style := func() sub.Style {
		current := sub.Defaults()[sub.Radio]
		current.Language, current.Top = selected.Get(), 78
		return current
	}
	preview := box(core.Style{Height: core.Pt(218), CornerRadius: 18, Overflow: core.Hidden}, scenery(),
		subtitle(sub.Radio, style, func() sub.Card { return sample(sub.Radio, style().Language) }, .8))
	next := view.primary("继续", func() {
		config := view.config.GetUntracked()
		if config.Onboarded && selected.GetUntracked() == config.Styles[sub.Radio].Language {
			view.startSetup()
			return
		}
		view.history.Break()
		view.edit(func(config *preferences) {
			for index := range config.Styles {
				name := selected.GetUntracked()
				if sub.Kind(index) > sub.Music {
					switch name {
					case "繁中":
						name = "简中"
					case "繁双语":
						name = "双语"
					}
				}
				config.Styles[index].Language = name
			}
		})
		view.startSetup()
	})
	next.Style.Width = core.Pt(190)
	hint := dynamic(func() string {
		if view.config.Get().Onboarded && selected.Get() == view.config.Get().Styles[sub.Radio].Language {
			return "继续将保留各频道的语言设置。选择其他语言可统一更改。"
		}
		return "选择所有频道的显示语言，之后可以逐个调整。"
	}, 14, view.muted)
	return view.setupPage(cx, view.setupHeader(welcome),
		centered(7, view.title("喜欢怎样看字幕？", 29), hint),
		preview, view.languageOptions(selected.Get, func(name string) {
			view.setupLanguage = name
			selected.Set(name)
		}),
		centered(16, dynamic(func() string {
			if selected.Get() == "繁中" || selected.Get() == "繁双语" {
				return "路人对白和警用电台仅提供简体中文与原文。"
			}
			return "上方为电台字幕示例"
		}, 13, view.muted), next))
}

func (view view) ready(cx *core.Scope) core.Node {
	finish := view.primary("打开字幕画布", view.finishSetup)
	finish.Style.Width, finish.Style.Height = core.Pt(226), core.Pt(44)
	finish.AutoFocus = true
	return view.setupPage(cx, centered(14, mark(74), view.title("一切就绪", 32),
		text("保持 ViceSub 运行，启动 GTA VI 就好。", 16, view.muted)),
		view.card(row(icon(lucide.PackageCheck(), 24, view.good), flexible(view.title("资源已安装", 15),
			text("四组字幕均已就绪，断网也能使用。", 13, view.muted))),
			view.divider(), row(icon(lucide.Gamepad2(), 24, view.accent), flexible(view.title("自动连接游戏", 15),
				dynamic(func() string {
					return "将自动查找 " + view.config.Get().Process + "，游戏重启后会重新连接。"
				}, 13, view.muted))),
			view.divider(), row(icon(lucide.Move(), 24, view.muted), flexible(view.title("直接拖动字幕", 15),
				text("在画布上点选和移动字幕。游戏中建议使用无边框窗口模式。", 13, view.muted)))),
		centered(6, finish))
}
