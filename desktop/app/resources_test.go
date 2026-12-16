package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"vicesub/internal/setup"
)

func savedPreferences(t *testing.T, app *nsgotest.App) preferences {
	t.Helper()
	raw, _ := app.Storage().GetItem("studio")
	var config preferences
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatal(err)
	}
	return config
}

func TestResourceLocation(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "字幕 数据")
	root := filepath.Join(parent, "GameSub")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(filepath.Dir(exe), "GameSub")
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return screen(cx, false)
	}, nsgotest.Size(850, 620))
	app.Press("role:button 资源库")
	app.Find("text:" + original)
	var choice string
	app.PickDirectories = func(request nsgotest.DirectoryPick) []core.Directory {
		if choice == "" {
			return nil
		}
		return []core.Directory{{Path: choice}}
	}
	app.Press("role:button 更改位置")
	if app.Exists("role:button 恢复默认下载位置") {
		t.Fatal("cancel changed the download location")
	}
	choice = parent
	app.Press("role:button 更改位置")
	app.WaitFor("text:"+root, 5*time.Second)
	if config := savedPreferences(t, app); config.DownloadDir != root || config.Directory != "" {
		t.Fatal(config.DownloadDir, config.Directory)
	}
	choice = root
	app.Press("role:button 更改位置")
	if config := savedPreferences(t, app); config.DownloadDir != root {
		t.Fatal(config.DownloadDir)
	}
	app.Press("role:button 恢复默认下载位置")
	app.WaitFor("text:"+original, 5*time.Second)
	if config := savedPreferences(t, app); config.DownloadDir != "" {
		t.Fatal(config.DownloadDir)
	}
}

func TestResourceSources(t *testing.T) {
	const custom = "https://example.test/databases/"
	release := setup.Release{Version: "2099.1.2"}
	var calls atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		model := newApplication(cx, false)
		model.latest = func(context.Context) (setup.Release, error) { return release, nil }
		model.measure = func(ctx context.Context, base, name string) (float64, error) {
			calls.Add(1)
			if name != release.Packages()[0].Name {
				t.Errorf("wrong asset %s", name)
			}
			switch base {
			case release.Base(false):
				return 420 << 10, nil
			case release.Base(true):
				return 0, context.DeadlineExceeded
			case "https://gh-proxy.com/" + release.Base(false),
				"https://ghproxy.imciel.com/" + release.Base(false),
				"https://fastgit.cc/" + release.Base(false):
				return 2 << 20, nil
			case custom:
				return 3 << 20, nil
			default:
				t.Errorf("unexpected source %s", base)
				return 0, errors.New("unknown source")
			}
		}
		return model.layout()
	}, nsgotest.Size(850, 620))
	app.Press("role:button 资源库")
	app.Press("role:button 检查更新")
	app.WaitFor("role:button 下载并安装", 5*time.Second)
	app.Type("id:source", "ftp://invalid")
	app.Find("text:请输入完整")
	if app.Enabled("role:button 下载并安装") || app.Enabled("role:button 全部测速") {
		t.Fatal("invalid address allowed")
	}
	app.Key("escape")
	app.Find("text:官方源")
	app.Type("id:source", custom)
	app.Key("enter")
	if config := savedPreferences(t, app); config.Source != customSource || config.Custom != custom {
		t.Fatal(config.Source, config.Custom)
	}
	app.Press("role:button 全部测速")
	app.WaitFor("text:最快  3.0 MiB/s", 5*time.Second)
	app.Find("text:420 KiB/s")
	app.Find("text:超时")
	capture(app, "library-sources")
	if int(calls.Load()) != sourceCount {
		t.Fatal(calls.Load())
	}
	app.Press("role:option /gh-proxy.com/")
	if config := savedPreferences(t, app); config.sourceURL(release) != "https://gh-proxy.com/"+release.Base(false) || config.Custom != custom {
		t.Fatal(config.Source, config.Custom)
	}
	app.Focus("id:source")
	app.Key("down")
	app.Press("role:option /ghfast.top/")
	if config := savedPreferences(t, app); config.Source != proxySource || config.Custom != custom {
		t.Fatal(config.Source, config.Custom)
	}
	app.Find("text:超时")
	app.Focus("id:source")
	app.Key("down")
	app.Press("role:option /example.test/")
	app.Find("text:最快  3.0 MiB/s")
	app.Press("role:button 关闭")
	app.Press("role:button 资源库")
	app.Find("text:" + custom)
	capture(app, "library")
}

func TestResourceDownload(t *testing.T) {
	location := t.TempDir()
	root := filepath.Join(location, "GameSub")
	release := setup.Release{Version: "2099.1.2"}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/mirror/"+release.Packages()[0].Name {
			t.Errorf("unexpected download %s", req.URL)
		}
		if requests.Add(1) == 1 {
			http.Error(resp, "offline", http.StatusServiceUnavailable)
			return
		}
		resp.Header().Set("Content-Length", "1048576")
		resp.Write(make([]byte, 512<<10))
		resp.(http.Flusher).Flush()
		<-req.Context().Done()
	}))
	t.Cleanup(server.Close)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return resourceScreen(cx, false, func(context.Context) (setup.Release, error) { return release, nil })
	}, nsgotest.Size(850, 620))
	app.PickDirectories = func(nsgotest.DirectoryPick) []core.Directory { return []core.Directory{{Path: location}} }
	app.Press("role:button 资源库")
	app.Press("role:button 检查更新")
	app.WaitFor("role:button 下载并安装", 5*time.Second)
	app.Press("role:button 更改位置")
	app.WaitFor("text:"+root, 5*time.Second)
	app.Type("id:source", server.URL+"/mirror/")
	app.Key("enter")
	app.Press("role:button 下载并安装")
	app.WaitFor("role:button 重试安装", 5*time.Second)
	app.Find("text:503")
	app.Press("role:button 重试安装")
	app.WaitFor("text:正在下载", 5*time.Second)
	if app.Enabled("role:button 更改位置") || app.Enabled("role:button 全部测速") {
		t.Fatal("installation settings changed during a download")
	}
	files, err := filepath.Glob(filepath.Join(root, ".install-*", release.Packages()[0].Name))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	capture(app, "library-download")
	app.Press("role:button 后台安装")
	app.Find("role:button /安装中/")
	app.Press("role:button 资源库")
	app.Press("role:button 取消")
	app.WaitFor("text:已取消", 5*time.Second)
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 || requests.Load() != 2 {
		t.Fatal(files, err, requests.Load())
	}
}

func TestCancelSpeedTest(t *testing.T) {
	const builtInCount = sourceCount - 1
	var stopped atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		model := newApplication(cx, false)
		model.measure = func(ctx context.Context, base, name string) (float64, error) {
			<-ctx.Done()
			stopped.Add(1)
			return 0, ctx.Err()
		}
		return model.layout()
	}, nsgotest.Size(850, 620))
	app.Press("role:button 资源库")
	app.Press("role:button 全部测速")
	app.Key("escape")
	app.Press("role:button 停止测速")
	app.WaitUntil(time.Second, func() bool { return int(stopped.Load()) == builtInCount })
	app.Press("role:button 全部测速")
	app.Key("escape")
	app.Press("role:button 关闭")
	app.WaitUntil(time.Second, func() bool { return int(stopped.Load()) == 2*builtInCount })
}

func TestSavedResourceLocation(t *testing.T) {
	root := os.Getenv("VICESUB_TEST_DB")
	if root == "" {
		t.Skip("set VICESUB_TEST_DB to a local database")
	}
	raw, err := json.Marshal(preferences{Onboarded: true, Process: "vicesub-fixture.exe", DownloadDir: root})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, Root, nsgotest.Storage(map[string]string{"studio": string(raw)}), nsgotest.Size(850, 620))
	app.Press("role:button 资源库")
	app.WaitFor("text:资源就绪，可离线使用", 12*time.Second)
	app.Find("text:" + root)
	app.Find("role:button 恢复默认下载位置")
}
