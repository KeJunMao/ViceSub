package setup

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"vicesub/internal/network"
)

func ValidSource(base string) bool {
	address, err := url.Parse(strings.TrimSpace(base))
	return err == nil && address.Hostname() != "" && (address.Scheme == "https" || address.Scheme == "http") &&
		address.User == nil && !strings.ContainsAny(base, "?#")
}

func packageRequest(ctx context.Context, base, name string) (*http.Request, error) {
	if !ValidSource(base) {
		return nil, fmt.Errorf("请输入 HTTP 或 HTTPS 下载目录")
	}
	address := strings.TrimRight(strings.TrimSpace(base), "/") + "/" + name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ViceSub")
	return req, nil
}

const sampleSize = 512 << 10

func MeasureSpeed(ctx context.Context, base, name string) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := packageRequest(ctx, base, name)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", sampleSize-1))
	req.Header.Set("Accept-Encoding", "identity")
	start := time.Now()
	resp, err := network.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var signature [4]byte
	if _, err := io.ReadFull(resp.Body, signature[:]); err != nil {
		return 0, err
	}
	if string(signature[:]) != "PK\x03\x04" {
		return 0, fmt.Errorf("下载源未返回 ZIP 文件")
	}
	count, err := io.Copy(io.Discard, io.LimitReader(resp.Body, sampleSize-4))
	if err != nil {
		return 0, err
	}
	if count == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	return float64(count+4) / time.Since(start).Seconds(), nil
}
