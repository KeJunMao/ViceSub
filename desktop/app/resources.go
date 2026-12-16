package main

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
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

func (view view) libraryHeader(title string) core.View {
	update := view.link("检查更新", lucide.RefreshCw(), func() { view.scan(checkLatest) })
	update.Disabled = view.busy
	return row(view.title(title, 22), dynamic(func() string {
		if version := view.plan.Get().Version; version != "" {
			return "最新发布 · " + version
		}
		return ""
	}, 13, view.muted), gap(), update, view.tool("关闭", lucide.X(), view.goTo(home)))
}

func (view view) resourceCard(children ...core.Node) core.View {
	card := view.card(children...)
	card.Style.Gap, card.Style.Padding, card.Style.CornerRadius = 0, core.Symmetric(3, 16), 16
	return card
}

func (view view) packageList(cx *core.Scope) core.Node {
	active := core.NewMemo(cx, func() int {
		if view.task.Get() != installResources {
			return -1
		}
		plan := view.plan.Get()
		for index, item := range plan.Items {
			if _, end := plan.ProgressRange(index); item.Pending() && view.progress.Get() < end {
				return index
			}
		}
		return len(plan.Items)
	})
	var rows []core.Node
	for index, pack := range (setup.Release{}).Packages() {
		if index > 0 {
			line := view.divider()
			line.Style.Margin.Left = 46
			rows = append(rows, line)
		}
		item := func() setup.Item {
			if items := view.plan.Get().Items; index < len(items) {
				return items[index]
			}
			return setup.Item{}
		}
		version := dynamic(func() string {
			current := item()
			if current.ID == "" {
				return ""
			}
			installed := current.Installed
			if installed == "" {
				installed = "本地库"
			}
			if current.Rebuild {
				return current.Version + " · 需重建警频索引"
			}
			if current.Update {
				return installed + "  →  " + current.Version
			}
			if current.Pending() {
				return current.Version
			}
			return installed
		}, 13, view.muted)
		amount := dynamic(func() string {
			if current := item(); current.ID != "" && current.Pending() {
				return size(current.Bytes)
			}
			return ""
		}, 13, view.muted)
		amount.Style.Width, amount.Style.TextAlign = core.Pt(84), core.TextAlignRight
		status := core.Dynamic(func(*core.Scope) core.Node {
			current := item()
			label, color := "待下载", view.muted
			switch {
			case current.ID == "":
				label = "检测中"
			case !current.Pending():
				label, color = "已就绪", view.good
			case index < active.Get():
				label, color = "已完成", view.good
			case index == active.Get():
				label, color = "安装中", view.accent
			case active.Get() >= 0:
				label = "等待中"
			case current.Zip != "":
				label, color = "本地 ZIP", view.accent
			case current.Update:
				label, color = "待更新", view.accent
			}
			dot := box(core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: color})
			badge := row(dot, strong(label, 13, color))
			badge.Style.Width, badge.Style.Gap, badge.Style.JustifyContent = core.Pt(80), 6, core.JustifyEnd
			return badge
		})
		kind := []sub.Kind{sub.Radio, sub.Music, sub.NPC, sub.Police}[index]
		entry := row(view.channelIcon(kind), strong(pack.Title(), 14, view.ink), gap(), version, amount, status)
		entry.Style.Height = core.Pt(49)
		rows = append(rows, entry)
	}
	return view.resourceCard(rows...)
}

func (view view) pathLabel(path func() string) core.Node {
	label := dynamic(path, 13, view.muted)
	label.MaxLines, label.EllipsizeMode = 1, core.EllipsizeMiddle
	return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}, Tooltip: dynamic(path, 13, view.ink), Children: []core.Node{label}}
}

func (view view) downloadOptions(picker *sourcePicker) core.Node {
	change := view.link("更改位置", lucide.FolderOpen(), view.chooseDestination)
	change.Disabled = view.busy
	location := row(strong("下载位置", 14, view.ink), view.pathLabel(func() string { return view.plan.Get().Root }),
		when(func() bool { return view.config.Get().DownloadDir != "" }, func() core.Node {
			reset := view.link("恢复默认", nil, func() { view.setDestination("") })
			reset.Label = "恢复默认下载位置"
			reset.Disabled = view.busy
			return reset
		}), change)
	location.Style.Height = core.Pt(48)
	source := box(core.Style{Padding: core.Symmetric(8, 0)}, picker.control())
	return view.resourceCard(location, view.divider(), source,
		when(func() bool { return picker.invalid() && !picker.open.Get() }, func() core.Node {
			return box(core.Style{Padding: core.Edges{Bottom: 9, Left: 68}},
				text("请输入有效的 HTTP 或 HTTPS 镜像目录地址", 13, view.warning))
		}))
}

func (view view) hasLocalZIP() bool {
	for _, item := range view.plan.Get().Items {
		if item.Pending() && item.Zip != "" {
			return true
		}
	}
	return false
}

func (view view) localOptions() core.Node {
	local := func(label string, symbol *core.SVG, press func()) base.Button {
		button := view.button(label, press, icon(symbol, 16, view.muted), strong(label, 13, view.muted))
		button.Disabled = view.busy
		button.Style.Background, button.Style.Padding = 0, core.Symmetric(7, 8)
		button.Style.Hover = &core.Style{Background: view.inset}
		return button
	}
	return stack(6,
		row(local("导入 ZIP", lucide.FileArchive(), view.chooseZIP),
			local("使用已有目录", lucide.FolderInput(), view.chooseDirectory), gap(),
			when(view.hasLocalZIP, func() core.Node {
				return local("忽略本地 ZIP", lucide.CloudDownload(), func() {
					for _, item := range view.plan.GetUntracked().Items {
						if item.Pending() && item.Zip != "" {
							view.imports[item.ID] = ""
						}
					}
					view.scan(detectLocal)
				})
			}),
			local("重新检测", lucide.ScanLine(), func() {
				for id, path := range view.imports {
					if path == "" {
						delete(view.imports, id)
					}
				}
				view.scan(detectLocal)
			})),
		when(func() bool { return view.config.Get().Directory != "" }, func() core.Node {
			return row(text("已有目录", 13, view.muted), view.pathLabel(func() string { return view.config.Get().Directory }),
				local("移除选择", lucide.X(), func() {
					view.edit(func(config *preferences) { config.Directory = "" })
					view.release = setup.Release{}
					view.scan(detectLocal)
				}))
		}))
}

func (view view) installButton(picker *sourcePicker) core.Node {
	label := func() string {
		plan := view.plan.Get()
		switch {
		case strings.HasPrefix(view.notice.Get(), "安装未完成"):
			return "重试安装"
		case plan.Ready():
			return "安装更新"
		case plan.Download == 0:
			return "从本地安装"
		default:
			return "下载并安装"
		}
	}
	install := view.primary("", func() {
		picker.commitQuery()
		view.scan(installResources)
	})
	install.LabelFunc = label
	name := strong("", 14, white)
	name.ContentFunc = label
	install.Children = []core.Node{icon(lucide.ArrowDownToLine(), 16, white), name}
	install.Disabled = func() bool { return view.busy() || view.plan.Get().Download > 0 && picker.invalid() }
	return install
}

func (view view) progressView() core.Node {
	stop := view.action("取消", nil, func() {
		if view.cancel != nil {
			view.cancel()
		}
	})
	installing := func() bool { return view.task.Get() == installResources }
	return stack(8, row(ui.Spinner{Size: 18, Label: "正在处理资源"}, flexible(dynamic(view.notice.Get, 14, view.ink)),
		when(installing, func() core.Node {
			return dynamic(func() string { return fmt.Sprintf("总进度 %.0f%%", view.progress.Get()*100) }, 13, view.muted)
		}),
		when(func() bool { return installing() && view.page.Get() == resources }, func() core.Node {
			return view.link("后台安装", nil, view.goTo(home))
		}),
		when(func() bool { return view.task.Get() != detectLocal }, func() core.Node { return stop })),
		when(installing, func() core.Node {
			return box(core.Style{Height: core.Pt(5), Background: view.line, CornerRadius: 3},
				core.View{StyleFunc: func() core.Style {
					return core.Style{Width: core.Pct(float32(view.progress.Get() * 100)), Height: core.Pt(5), Background: view.fill, CornerRadius: 3}
				}})
		}))
}

func (view view) noticeView() core.Node {
	return when(func() bool { return view.notice.Get() != "" && !view.busy() }, func() core.Node {
		message := dynamic(view.notice.Get, 13, view.warning)
		message.MaxLines = 2
		detail := flexible(message)
		detail.Tooltip = dynamic(view.notice.Get, 13, view.ink)
		return row(icon(lucide.Info(), 17, view.warning), detail,
			when(func() bool {
				return strings.HasPrefix(view.notice.Get(), "查询更新失败") && view.page.Get() == prepare
			}, func() core.Node {
				return view.link("重新查询", lucide.RefreshCw(), func() { view.scan(checkLatest) })
			}))
	})
}

func (view view) resourceActions(picker *sourcePicker) core.Node {
	return choose(view.busy, view.progressView, func() core.Node {
		return choose(func() bool { return view.plan.Get().Pending() }, func() core.Node {
			amount := strong("", 15, view.ink)
			amount.ContentFunc = func() string {
				if bytes := view.plan.Get().Download; bytes > 0 {
					return "下载 " + size(bytes)
				}
				return "已找到本地安装包，无需下载"
			}
			summary := flexible(amount, dynamic(func() string {
				plan := view.plan.Get()
				space := "预计需要 " + size(plan.Space) + " 可用空间"
				if plan.Ready() {
					return space + " · 更新期间暂停识别"
				}
				return space
			}, 13, view.muted))
			return row(summary, when(func() bool {
				for _, item := range view.plan.Get().Items {
					if item.Update {
						return true
					}
				}
				return false
			}, func() core.Node {
				return view.link("暂不更新", nil, func() {
					view.release = setup.Release{}
					clear(view.imports)
					view.scan(detectLocal)
				})
			}), view.installButton(picker))
		}, func() core.Node {
			return row(icon(lucide.CircleCheck(), 19, view.good), flexible(dynamic(func() string {
				plan := view.plan.Get()
				if !plan.Ready() {
					return "正在检测本地资源…"
				}
				if plan.Version != "" {
					return "已是最新版本，可离线使用"
				}
				return "资源就绪，可离线使用"
			}, 14, view.ink)), view.action("完成", nil, view.goTo(home)))
		})
	})
}

func (view view) resourcePanel(cx *core.Scope, scroll bool) core.Node {
	picker := view.newSourcePicker(cx)
	content := stack(12, view.packageList(cx), view.downloadOptions(picker), view.localOptions())
	var body core.Node = content
	if scroll {
		body = core.Scroll{Style: core.Style{FlexShrink: core.Shrink(1)}, Children: []core.Node{content}}
	}
	footer := stack(10, view.noticeView(), view.resourceActions(picker))
	panel := stack(12, body, view.divider(), footer)
	panel.Style.FlexShrink = core.Shrink(1)
	return panel
}

func (view view) library(cx *core.Scope) core.Node {
	return view.resourcePanel(cx, true)
}
