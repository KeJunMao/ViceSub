package main

import (
	"fmt"
	"strings"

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

func (view view) spaceSummary() string {
	plan := view.plan.Get()
	switch {
	case len(plan.Items) == 0:
		return "正在检测本地资源…"
	case !plan.Pending() && plan.Version != "":
		return "已是最新版本，可离线使用"
	case !plan.Pending():
		return "资源就绪，可离线使用"
	case plan.Download == 0:
		return "已找到本地安装包，无需下载。预计需要 " + size(plan.Space) + " 空间"
	default:
		return "下载 " + size(plan.Download) + "，预计需要 " + size(plan.Space) + " 可用空间"
	}
}

func (view view) packageList() core.Node {
	var rows []core.Node
	for index, pack := range (setup.Release{}).Packages() {
		if index > 0 {
			rows = append(rows, view.divider())
		}
		item := func() setup.Item {
			if items := view.plan.Get().Items; index < len(items) {
				return items[index]
			}
			return setup.Item{}
		}
		detail := func() string {
			current := item()
			if current.ID == "" {
				return ""
			}
			version := current.Installed
			if version == "" {
				version = "本地库"
			}
			if !current.Pending() {
				return version
			}
			next := current.Version + "   ·   " + size(current.Bytes)
			if current.Update {
				return version + "  →  " + next
			}
			return next
		}
		status := core.Text{ContentFunc: func() string {
			current := item()
			switch {
			case current.ID == "":
				return "检测中"
			case !current.Pending():
				return "已就绪"
			case current.Zip != "":
				return "本地 ZIP"
			case current.Update:
				return "待更新"
			default:
				return "待下载"
			}
		}, StyleFunc: func() core.Style {
			color := view.accent
			if !item().Pending() {
				color = view.good
			}
			return core.Style{Color: color, FontSize: 13, FontWeight: core.FontWeightSemibold, TextAlign: core.TextAlignRight, Width: core.Pt(62)}
		}}
		kind := []sub.Kind{sub.Radio, sub.Music, sub.NPC, sub.Police}[index]
		entry := row(view.channelIcon(kind), strong(pack.Title(), 14, view.ink), gap(), dynamic(detail, 13, view.muted), status)
		entry.Style.Height = core.Pt(54)
		rows = append(rows, entry)
	}
	return stack(0, rows...)
}

func (view view) sourceOptions() core.Node {
	var sources []core.Node
	for index, source := range []string{"官方源", "国内镜像", "自定义镜像"} {
		sources = append(sources, view.option(source, func() bool { return view.config.Get().Source == index }, func() {
			view.edit(func(config *preferences) { config.Source = index })
		}))
	}
	return stack(9, row(strong("下载来源", 14, view.ink), flexible(view.segments(sources...))),
		choose(func() bool { return view.config.Get().Source == 2 }, func() core.Node {
			return view.field("custom", "镜像地址", "https://mirror.example.com/databases/", func() string {
				return view.config.Get().Custom
			}, func(value string) { view.edit(func(config *preferences) { config.Custom = value }) })
		}, func() core.Node {
			return dynamic(func() string {
				if view.config.Get().Source == 1 {
					return "ghfast.top 提供第三方代理，请仅使用可信来源。"
				}
				return "GitHub Releases   ·   liusihang / Veyra-LocalizationPlus"
			}, 12, view.muted)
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
	return stack(6,
		when(view.hasLocalZIP, func() core.Node {
			return row(text("优先使用本地原包", 13, view.muted), gap(), view.link("忽略本地 ZIP", nil, func() {
				for _, item := range view.plan.GetUntracked().Items {
					view.imports[item.ID] = ""
				}
				view.scan(detectLocal)
			}))
		}),
		when(func() bool { return view.config.Get().Directory != "" }, func() core.Node {
			return row(flexible(dynamic(func() string { return "检测目录   " + view.config.Get().Directory }, 13, view.muted)),
				view.link("移除选择", nil, func() {
					view.edit(func(config *preferences) { config.Directory = "" })
					view.release = setup.Release{}
					view.scan(detectLocal)
				}))
		}))
}

func (view view) installButton() core.Node {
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
	install := view.primary("", func() { view.scan(installResources) })
	install.LabelFunc = label
	name := strong("", 14, white)
	name.ContentFunc = label
	install.Children = []core.Node{icon(lucide.ArrowDownToLine(), 16, white), name}
	install.Disabled = func() bool { return !view.plan.Get().Pending() || view.busy() }
	return install
}

func (view view) progressView() core.Node {
	stop := view.action("取消", nil, func() {
		if view.cancel != nil {
			view.cancel()
		}
	})
	return stack(9, row(ui.Spinner{Size: 19, Label: "正在处理资源"}, dynamic(view.notice.Get, 14, view.ink), gap(),
		when(func() bool { return view.task.Get() == installResources }, func() core.Node {
			return dynamic(func() string { return fmt.Sprintf("总进度 %.0f%%", view.progress.Get()*100) }, 13, view.muted)
		}), stop),
		when(func() bool { return view.task.Get() == installResources }, func() core.Node {
			return box(core.Style{Height: core.Pt(6), Background: view.line, CornerRadius: 3},
				core.View{StyleFunc: func() core.Style {
					return core.Style{Width: core.Pct(float32(view.progress.Get() * 100)), Height: core.Pt(6), Background: view.fill, CornerRadius: 3}
				}})
		}))
}

func (view view) noticeView() core.Node {
	return when(func() bool { return view.notice.Get() != "" && !view.busy() }, func() core.Node {
		return row(icon(lucide.Info(), 17, view.warning), flexible(dynamic(view.notice.Get, 13, view.warning)),
			when(func() bool {
				return strings.HasPrefix(view.notice.Get(), "查询更新失败") && view.page.Get() == prepare
			}, func() core.Node {
				return view.link("重新查询", lucide.RefreshCw(), func() { view.scan(checkLatest) })
			}))
	})
}

func (view view) library(*core.Scope) core.Node {
	update := view.link("检查更新", lucide.RefreshCw(), func() { view.scan(checkLatest) })
	update.Disabled = view.busy
	header := row(view.title("字幕数据库", 17), gap(), dynamic(func() string {
		if version := view.plan.Get().Version; version != "" {
			return "最新发布 · " + version
		}
		return ""
	}, 13, view.muted), update)
	details := view.card(header, view.packageList(), view.divider(), choose(view.busy, view.progressView, func() core.Node {
		return stack(8, view.noticeView(),
			row(flexible(dynamic(view.spaceSummary, 14, view.ink)),
				when(func() bool { return view.plan.Get().Pending() }, view.installButton)),
			when(func() bool {
				for _, item := range view.plan.Get().Items {
					if item.Update {
						return true
					}
				}
				return false
			}, func() core.Node {
				return row(text("更新期间识别会暂停，完成后自动恢复。", 13, view.muted), gap(),
					view.link("暂不更新", nil, func() {
						view.release = setup.Release{}
						clear(view.imports)
						view.scan(detectLocal)
					}))
			}))
	}))
	details.Style.Gap = 9
	return stack(16, details, when(func() bool { return !view.busy() }, func() core.Node {
		return view.card(view.sourceOptions(), view.divider(),
			row(view.action("导入 ZIP", lucide.FileArchive(), view.chooseZIP),
				view.action("选择数据库目录", lucide.FolderOpen(), view.chooseDirectory), gap(),
				view.link("重新检测", lucide.ScanLine(), func() { view.scan(detectLocal) })),
			view.localOptions(), dynamic(func() string { return "安装目录   " + view.plan.Get().Root }, 12, view.muted))
	}))
}
