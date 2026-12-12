package setup

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

type Report func(message string, fraction float64)

func (plan Plan) Install(ctx context.Context, base string, report Report) error {
	if err := os.MkdirAll(plan.Root, 0755); err != nil {
		return err
	}
	root, err := windows.UTF16PtrFromString(plan.Root)
	if err != nil {
		return err
	}
	var free uint64
	if err = windows.GetDiskFreeSpaceEx(root, &free, nil, nil); err != nil {
		return err
	}
	if free < uint64(plan.Space) {
		return fmt.Errorf("空间不足，可用 %.2f GiB", float64(free)/(1<<30))
	}
	var total, done int64
	for _, item := range plan.Items {
		if item.Pending() {
			total += max(1, item.Bytes)
		}
	}
	for _, item := range plan.Items {
		if !item.Pending() {
			continue
		}
		weight := max(1, item.Bytes)
		progress := func(message string, fraction float64) {
			if item.Zip != "" {
				fraction = max(0, (fraction-.52)/.48)
			}
			report(message, (float64(done)+float64(weight)*fraction)/float64(total))
		}
		if err = installOne(ctx, plan.Root, item, base, progress); err != nil {
			return fmt.Errorf("%s · %w", item.Title(), err)
		}
		done += weight
	}
	return nil
}

func installOne(ctx context.Context, root string, item Item, base string, report Report) error {
	temp, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if item.Zip == "" {
		item.Zip = filepath.Join(temp, item.Name)
		if err = download(ctx, base, item, report); err != nil {
			return err
		}
	}
	archive, err := zip.OpenReader(item.Zip)
	if err != nil {
		return fmt.Errorf("无法打开 ZIP · %w", err)
	}
	defer archive.Close()
	stage := filepath.Join(temp, item.ID)
	if err = os.Mkdir(stage, 0755); err != nil {
		return err
	}
	report("正在解压 · "+item.Title(), .52)
	for _, name := range runtimeFiles(item.ID) {
		path := "GameSub/" + item.ID + "/" + name
		if item.ID == "police" && name == "unified.postings.index.json" {
			path = "GameSub/.distribution/police/" + name
		}
		src, err := archive.Open(path)
		if err != nil {
			return err
		}
		limit := int64(2 << 30)
		if strings.HasSuffix(name, "index.json") {
			limit = 1 << 20
		} else if strings.HasSuffix(name, "offsets.npy") {
			limit = 128 + 8*(1<<20+1)
		}
		err = writeFile(ctx, filepath.Join(stage, name), src, limit)
		src.Close()
		if err != nil {
			return err
		}
	}
	if item.ID == "police" {
		if err = police(ctx, &archive.Reader, stage, func(value float64) { report("重建警用电台索引", .53+value*.40) }); err != nil {
			return err
		}
	}
	report("正在验证 · "+item.Title(), .95)
	if err = checkDatabase(stage, item.ID); err != nil {
		return fmt.Errorf("数据库无法读取 · %w", err)
	}
	if err = os.WriteFile(filepath.Join(stage, versionFile), []byte(item.Version), 0644); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	dest := filepath.Join(root, item.ID)
	backup := dest + fmt.Sprintf(".old-%d", time.Now().UnixNano())
	if _, err = os.Stat(dest); err == nil {
		if err = os.Rename(dest, backup); err != nil {
			return err
		}
	}
	if err = os.Rename(stage, dest); err != nil {
		os.Rename(backup, dest)
		return err
	}
	report(item.Title()+" 已完成", 1)
	return nil
}

func runtimeFiles(id string) []string {
	switch id {
	case "police":
		return []string{"unified.engine.json", "unified.postings.index.json"}
	case "npc":
		return []string{"engine.json", "conversations.json", "fingerprints.sqlite", "subtitles.zh-Hans.sqlite",
			"npc.postings.index.json", "npc.postings.counts.npy", "npc.postings.offsets.npy", "npc.postings.packed.npy"}
	default:
		return []string{"engine.json", "tracks.sqlite", "subtitles.zh-Hans.sqlite", "subtitles.zh-Hant.sqlite",
			"postings.index.json", "postings.counts.npy", "postings.offsets.npy", "postings.packed.npy"}
	}
}

type contextReader struct {
	ctx   context.Context
	input io.Reader
}

func (reader contextReader) Read(buf []byte) (int, error) {
	if reader.ctx.Err() != nil {
		return 0, reader.ctx.Err()
	}
	return reader.input.Read(buf)
}

func writeFile(ctx context.Context, path string, input io.Reader, limit int64) error {
	output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	written, err := io.CopyBuffer(output, contextReader{ctx, io.LimitReader(input, limit+1)}, make([]byte, 256<<10))
	if written > limit {
		err = fmt.Errorf("%s 超过大小限制", filepath.Base(path))
	}
	if closeErr := output.Close(); err == nil {
		err = closeErr
	}
	return err
}

func download(ctx context.Context, base string, item Item, report Report) error {
	address, err := url.Parse(strings.TrimSpace(base))
	if err != nil || address.Host == "" || (address.Scheme != "https" && address.Scheme != "http") || address.User != nil || address.RawQuery != "" || address.Fragment != "" {
		return fmt.Errorf("请输入 HTTP 或 HTTPS 下载目录")
	}
	address.Path = strings.TrimRight(address.Path, "/") + "/" + item.Name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return err
	}
	report("正在连接下载源 · "+item.Title(), 0)
	client := http.Client{Timeout: 2 * time.Hour}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败 · %s", resp.Status)
	}
	if resp.ContentLength > 8<<30 {
		return fmt.Errorf("下载大小异常")
	}
	if resp.ContentLength > 0 {
		item.Bytes = resp.ContentLength
	}
	counter := &meter{item: item, report: report}
	return writeFile(ctx, item.Zip, io.TeeReader(resp.Body, counter), 8<<30)
}

type meter struct {
	item     Item
	report   Report
	received int64
	last     time.Time
}

func (meter *meter) Write(buf []byte) (int, error) {
	meter.received += int64(len(buf))
	if time.Since(meter.last) > 100*time.Millisecond || meter.received == meter.item.Bytes {
		meter.last = time.Now()
		ratio := min(1.0, float64(meter.received)/float64(meter.item.Bytes))
		meter.report(fmt.Sprintf("正在下载 · %s  %.1f%%", meter.item.Title(), ratio*100), ratio*.47)
	}
	return len(buf), nil
}
