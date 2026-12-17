package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"vicesub/internal/live"
	"vicesub/internal/setup"
	"vicesub/internal/sub"
	"vicesub/internal/win"
)

const (
	home = iota
	resources
	options
	processes
	diagnostics
	updateDetails
	recapPage
	welcome
	language
	prepare
	ready
)

const defaultProcess = "vodka.exe"

type subtitleSettings struct {
	Styles           sub.Styles
	SeparatePrograms bool
}

type preferences struct {
	subtitleSettings
	Process, Directory, Custom string
	DownloadDir                string
	Source                     int
	Background                 bool
	ExcludeFromCapture         bool
	Onboarded, Night           bool
}

type application struct {
	cx                *core.Scope
	config            *core.Signal[preferences]
	history           *core.History[subtitleSettings]
	setupLanguage     string
	page              *core.Signal[int]
	kind              *core.Signal[sub.Kind]
	program           *core.Signal[sub.Kind]
	scene             *core.Signal[int]
	custom            *core.Signal[string]
	screenshot        *core.Signal[core.Size]
	grid              *core.Signal[bool]
	nativeIntro       *core.Signal[bool]
	paused            *core.Signal[bool]
	task              *core.Signal[resourceTask]
	status            *core.Signal[live.Status]
	openEditor        func()
	activeEditor      *core.Signal[*gameEditor]
	editorKey         *core.Signal[core.HotKeyState]
	recap             sub.Recap
	recapSize         *core.Signal[int]
	recapPID          uint32
	plan              *core.Signal[*setup.Plan]
	notice, saveError *core.Signal[string]
	stopSave          func() bool
	savePending       bool
	crash             *core.Signal[crashInfo]
	updates           *appUpdates
	seenCrash         *core.Signal[string]
	progress          *core.Signal[float64]
	imports           map[string]string
	release           setup.Release
	latest            func(context.Context) (setup.Release, error)
	measure           func(context.Context, string, string) (float64, error)
	defaultRoot       string
	pid               uint32
	changes           chan live.Options
	stop, cancel      context.CancelFunc
	stopped           <-chan struct{}
	generation        int
}

func Root(cx *core.Scope) core.Node {
	return screen(cx, true)
}

func screen(cx *core.Scope, detect bool) core.Node {
	return newApplication(cx, detect).layout()
}

func newApplication(cx *core.Scope, detect bool) *application {
	cx.SetTitle("ViceSub")
	defaults := preferences{Process: defaultProcess, Background: true, Night: true, subtitleSettings: subtitleSettings{Styles: sub.Defaults()}}
	config := defaults
	if raw, exists := cx.Storage().GetItem("studio"); exists {
		if json.Unmarshal([]byte(raw), &config) != nil {
			config = defaults
		}
		if config.Source < officialSource || config.Source >= sourceCount || config.Source == customSource && !setup.ValidSource(config.Custom) {
			config.Source = officialSource
		}
		if !filepath.IsAbs(config.DownloadDir) {
			config.DownloadDir = ""
		}
	}
	exe, err := os.Executable()
	defaultRoot := filepath.Join(filepath.Dir(exe), "GameSub")
	if err != nil {
		defaultRoot = filepath.Join(cx.DataDir(), "GameSub")
	}
	start := home
	if detect && !config.Onboarded {
		start = welcome
	}
	seen, _ := cx.Storage().GetItem("seenCrash")
	_, introduced := cx.Storage().GetItem("nativeIntro")
	app := &application{
		crash: core.NewSignal(cx, crashInfo{}), seenCrash: core.NewSignal(cx, seen),
		nativeIntro: core.NewSignal(cx, detect && config.Onboarded && !introduced),
		cx:          cx, config: core.NewSignal(cx, config), page: core.NewSignal(cx, start), kind: core.NewSignal(cx, sub.Music),
		program: core.NewSignal(cx, sub.Radio),
		scene:   core.NewSignal(cx, 0), custom: core.NewSignal(cx, ""), screenshot: core.NewSignal(cx, core.Size{}), grid: core.NewSignal(cx, false),
		history: core.NewHistory(cx, config.subtitleSettings, core.HistoryOptions{Merge: 350 * time.Millisecond}),
		paused:  core.NewSignal(cx, false), task: core.NewSignal(cx, idle), status: core.NewSignal(cx, live.Status{Message: "正在检查资源"}),
		recapSize: core.NewSignal(cx, 0),
		plan:      core.NewSignal(cx, &setup.Plan{Root: config.destination(defaultRoot)}), notice: core.NewSignal(cx, ""), progress: core.NewSignal(cx, 0.0),
		saveError: core.NewSignal(cx, ""), imports: make(map[string]string), latest: setup.Latest, measure: setup.MeasureSpeed, defaultRoot: defaultRoot,
	}
	cx.Cleanup(func() {
		app.recap.Reset()
		if app.savePending {
			app.save()
		}
		if app.cancel != nil {
			app.cancel()
		}
		if app.stop != nil {
			app.stop()
		}
	})
	app.initUpdates(core.App())
	app.overlay()
	if detect {
		if !introduced {
			if err := cx.Storage().SetItem("nativeIntro", "1"); err != nil {
				app.saveError.Set("保存失败 · " + err.Error())
			}
		}
		app.loadCrash()
		app.scan(detectLocal)
	}
	return app
}

func (app *application) options() live.Options {
	config := app.config.GetUntracked()
	return live.Options{Target: win.Process{ID: app.pid, Name: config.Process}, Background: config.Background, Paused: app.paused.GetUntracked(), Styles: config.Styles}
}

func (app *application) notify() {
	if app.changes != nil {
		select {
		case <-app.changes:
		default:
		}
		app.changes <- app.options()
	}
}

func (app *application) update(change func(*preferences)) {
	config := app.config.GetUntracked()
	change(&config)
	app.history.Set(config.subtitleSettings)
	app.config.Set(config)
	app.notify()
}

func (app *application) edit(change func(*preferences)) {
	app.update(change)
	if app.stopSave != nil {
		app.stopSave()
		app.stopSave = nil
	}
	app.save()
}

func (app *application) editSlider(change func(*preferences)) {
	app.update(change)
	if app.stopSave == nil {
		app.save()
	} else {
		app.stopSave()
		app.savePending = true
	}
	app.cx.Run(func() {
		app.stopSave = app.cx.AfterFunc(200*time.Millisecond, func() {
			app.stopSave = nil
			if app.savePending {
				app.save()
			}
		})
	})
}

func (app *application) save() {
	app.savePending = false
	raw, err := json.Marshal(app.config.GetUntracked())
	if err == nil {
		err = app.cx.Storage().SetItem("studio", string(raw))
	}
	if err != nil {
		app.saveError.Set("保存失败 · " + err.Error())
	} else {
		app.saveError.Set("")
	}
}

type resourceTask int

const (
	idle resourceTask = iota
	detectLocal
	checkLatest
	installResources
)

func (app *application) busy() bool { return app.task.Get() != idle }

func (app *application) startSetup() {
	plan := app.plan.GetUntracked()
	if plan.Ready() {
		app.page.Set(ready)
		return
	}
	app.page.Set(prepare)
	if plan.Download > 0 && plan.Version == "" && app.notice.GetUntracked() == "" {
		app.scan(checkLatest)
	}
}

func (app *application) finishSetup() {
	app.setupLanguage = ""
	if !app.config.GetUntracked().Onboarded {
		app.history.Clear()
	}
	app.edit(func(config *preferences) { config.Onboarded = true })
	app.page.Set(home)
}

func (app *application) scan(task resourceTask) {
	if app.task.GetUntracked() != idle {
		return
	}
	app.task.Set(task)
	app.progress.Set(0)
	app.notice.Set("正在检测本地数据库…")
	config := app.config.GetUntracked()
	release := app.release
	base := config.sourceURL(release)
	root := config.destination(app.defaultRoot)
	working, _ := os.Getwd()
	dirs := []string{config.Directory, filepath.Dir(app.defaultRoot), working, filepath.Join(app.cx.DataDir(), "GameSub")}
	if _, err := os.Stat(filepath.Join(working, "nsgo.yaml")); err == nil {
		dirs = append(dirs, filepath.Dir(working))
		if filepath.Base(filepath.Dir(working)) == "desktop" {
			dirs = append(dirs, filepath.Dir(filepath.Dir(working)))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	app.cancel = cancel
	plan := app.plan.GetUntracked()
	var stopped <-chan struct{}
	if task == checkLatest {
		app.notice.Set("正在查询最新数据库版本…")
	}
	if task == installResources {
		app.notice.Set("正在准备安装…")
		app.cx.SetTaskProgress(core.TaskProgress{State: core.TaskProgressIndeterminate})
	}
	if task == installResources && app.stop != nil {
		app.generation++
		app.stop()
		stopped = app.stopped
		app.stop, app.changes = nil, nil
		app.status.Set(live.Status{Message: "正在安装资源…"})
	}
	go func() {
		var err error
		if task == checkLatest {
			var latest setup.Release
			latest, err = app.latest(ctx)
			if err == nil {
				release = latest
			}
		}
		if task == installResources {
			if stopped != nil {
				<-stopped
			}
			err = plan.Install(ctx, base, func(label string, fraction float64) {
				app.cx.Post(func() {
					app.notice.Set(label)
					app.progress.Set(fraction)
					app.cx.SetTaskProgress(core.TaskProgress{State: core.TaskProgressNormal, Value: fraction})
				})
			})
		}
		result := release.Scan(root, dirs, app.imports)
		app.cx.Post(func() {
			cancel()
			app.cancel = nil
			app.release = release
			app.plan.Set(&result)
			app.task.Set(idle)
			if task == installResources {
				app.cx.SetTaskProgress(core.TaskProgress{})
			}
			app.progress.Set(0)
			app.notice.Set("")
			if errors.Is(err, context.Canceled) {
				app.notice.Set("已取消")
			} else if err != nil && task == checkLatest {
				app.notice.Set("查询更新失败，仍可使用当前资源或导入 ZIP · " + err.Error())
			} else if err != nil {
				app.notice.Set("安装未完成 · " + err.Error())
			}
			if app.page.GetUntracked() == prepare {
				if result.Ready() && !result.Pending() && err == nil {
					app.page.Set(ready)
				} else if task == detectLocal && len(plan.Items) == 0 {
					app.startSetup()
				}
			}
			if task != checkLatest {
				app.listen(result)
			}
		})
	}()
}

func (app *application) listen(plan setup.Plan) {
	app.generation++
	generation := app.generation
	if app.stop != nil {
		app.stop()
		app.changes = nil
	}
	dirs := map[string]string{}
	for _, item := range plan.Items {
		if item.Dir != "" {
			dirs[item.ID] = item.Dir
		}
	}
	if len(dirs) == 0 {
		app.status.Set(live.Status{Message: "请先完成资源设置"})
		return
	}
	app.status.Set(live.Status{Message: "正在打开音频指纹库…"})
	ctx, cancel := context.WithCancel(context.Background())
	app.stop = cancel
	app.changes = make(chan live.Options, 1)
	stopped := make(chan struct{})
	app.stopped = stopped
	options, changes := app.options(), app.changes
	go func() {
		defer close(stopped)
		live.Run(ctx, dirs, options, changes, func(status live.Status) {
			app.cx.Post(func() {
				if generation == app.generation {
					app.receive(status)
				}
			})
		})
	}()
}

func (app *application) receive(status live.Status) {
	if !status.Failure && status.PID != app.recapPID {
		app.recapPID = status.PID
		app.recap.Reset()
		app.recapSize.Set(0)
	}
	app.status.Set(status)
}

func (app *application) chooseZIP() {
	app.cx.PickFiles(core.PickFilesOptions{Title: "选择原始数据库 ZIP", Multiple: true, Types: []string{".zip"}}, func(files []core.File, err error) {
		if err != nil {
			app.notice.Set(err.Error())
			return
		}
		if len(files) == 0 || app.task.GetUntracked() != idle {
			return
		}
		picked := map[string]string{}
		for _, file := range files {
			if pack, ok := setup.ParsePackage(file.Name); ok {
				picked[pack.ID] = file.Path
			}
		}
		if len(picked) == 0 {
			app.notice.Set("未找到数据库 ZIP，请保留含版本日期的原始文件名。")
			return
		}
		for id, path := range picked {
			app.imports[id] = path
		}
		app.release = setup.Release{}
		app.scan(detectLocal)
	})
}

func (app *application) chooseDirectory() {
	app.cx.PickDirectories(core.PickDirectoriesOptions{Title: "选择 GameSub 或其上级目录"}, func(dirs []core.Directory, err error) {
		if err != nil {
			app.notice.Set(err.Error())
			return
		}
		if len(dirs) == 0 || app.task.GetUntracked() != idle {
			return
		}
		app.edit(func(config *preferences) { config.Directory = dirs[0].Path })
		app.release = setup.Release{}
		app.scan(detectLocal)
	})
}

func (config preferences) destination(defaultRoot string) string {
	if config.DownloadDir != "" {
		return config.DownloadDir
	}
	return defaultRoot
}

func (app *application) setDestination(dir string) {
	if dir != "" {
		dir = filepath.Clean(dir)
		if !strings.EqualFold(filepath.Base(dir), "GameSub") {
			dir = filepath.Join(dir, "GameSub")
		}
		if strings.EqualFold(dir, app.defaultRoot) {
			dir = ""
		}
	}
	if app.task.GetUntracked() != idle || app.config.GetUntracked().DownloadDir == dir {
		return
	}
	app.edit(func(config *preferences) { config.DownloadDir = dir })
	app.scan(detectLocal)
}

func (app *application) chooseDestination() {
	options := core.PickDirectoriesOptions{Title: "选择下载位置，资源将安装到 GameSub 文件夹", Button: "选择位置",
		Start: filepath.Dir(app.plan.GetUntracked().Root)}
	app.cx.PickDirectories(options, func(dirs []core.Directory, err error) {
		if err != nil {
			app.notice.Set("无法选择下载位置 · " + err.Error())
			return
		}
		if len(dirs) > 0 && filepath.IsAbs(dirs[0].Path) {
			app.setDestination(dirs[0].Path)
		}
	})
}

func (app *application) resourceStatus() string {
	if app.task.Get() == installResources {
		return fmt.Sprintf("正在安装  %.0f%%", app.progress.Get()*100)
	}
	plan := app.plan.Get()
	if len(plan.Items) == 0 {
		return "检查中"
	}
	count := 0
	for _, item := range plan.Items {
		if item.Dir != "" {
			count++
		}
	}
	if app.status.Get().Failure {
		return "数据库打开失败"
	}
	return fmt.Sprintf("%d / %d 资源就绪", count, len(plan.Items))
}

func main() {
	nsgo.Run(func(cx *core.Scope) {
		cx.SetShutdownMode(core.ShutdownOnMainWindowClose)
		nsgo.SetMainView(cx, Root)
	}, nsgo.WindowSize(1220, 760), nsgo.WindowConstraints(core.WindowConstraints{MinWidth: 850, MinHeight: 620}))
}
