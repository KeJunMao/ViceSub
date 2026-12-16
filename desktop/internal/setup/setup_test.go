package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, title string) []byte {
	return packageFixture(t, "radio", title)
}

func packageFixture(t *testing.T, id, title string) []byte {
	t.Helper()
	temp := t.TempDir()
	for name, schema := range map[string]string{
		"tracks.sqlite":            "CREATE TABLE tracks(n, id, duration, title, info); INSERT INTO tracks VALUES(1,'song',30,'test','{}')",
		"subtitles.zh-Hans.sqlite": "CREATE TABLE subtitle_cue(audio_id,a,b,src,zh); INSERT INTO subtitle_cue VALUES('song',0,1,'test','测试')",
	} {
		db, err := sql.Open("sqlite3", filepath.Join(temp, name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(schema); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, name := range append(runtimeFiles(id), "../outside") {
		entry, err := writer.Create("GameSub/" + id + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		data := []byte(title)
		switch name {
		case "postings.index.json":
			data = []byte(`{"signature":"[1, 11025, 70, 512, 256]","frame_bits":19,"cap":240,"stored_rows":1}`)
		case "postings.offsets.npy":
			data = make([]byte, 128+4*(1<<20+1))
			copy(data, "\x93NUMPY\x01\x00\x76\x00")
			binary.LittleEndian.PutUint32(data[len(data)-4:], 1)
		case "postings.packed.npy":
			data = make([]byte, 132)
			copy(data, "\x93NUMPY\x01\x00\x76\x00")
			binary.LittleEndian.PutUint32(data[128:], 1<<19)
		case "tracks.sqlite", "subtitles.zh-Hans.sqlite", "subtitles.zh-Hant.sqlite":
			data, err = os.ReadFile(filepath.Join(temp, strings.ReplaceAll(name, "Hant", "Hans")))
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err = entry.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func TestBatchProgress(t *testing.T) {
	packs := Release{}.Packages()
	root := t.TempDir()
	items := []Item{{Pack: packs[0]}, {Pack: packs[2], Dir: "installed"}, {Pack: packs[1]}}
	for _, index := range []int{0, 2} {
		item := &items[index]
		item.Zip = filepath.Join(root, item.Name)
		if err := os.WriteFile(item.Zip, packageFixture(t, item.ID, item.ID), 0600); err != nil {
			t.Fatal(err)
		}
	}
	plan := Plan{Root: root, Items: items}
	var last float64
	var completed []float64
	err := plan.Install(t.Context(), "", func(message string, fraction float64) {
		if fraction < last || fraction > 1 {
			t.Fatalf("invalid progress %f to %f at %s", last, fraction, message)
		}
		if strings.HasSuffix(message, "已完成") {
			completed = append(completed, fraction)
		}
		last = fraction
	})
	first := float64(packs[0].Bytes) / float64(packs[0].Bytes+packs[1].Bytes)
	if err != nil || len(completed) != 2 || completed[0] != first || completed[1] != 1 {
		t.Fatalf("expected completion at %f and 1, got %v, error %v", first, completed, err)
	}
}

func TestDownloadRetry(t *testing.T) {
	archive := fixture(t, "fixture")
	item := Item{Pack: Release{}.Packages()[0]}
	server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/broken/" + item.Name:
			resp.Write(make([]byte, len(archive)))
		case "/mirror/" + item.Name:
			resp.Write(archive)
		default:
			http.Error(resp, "unavailable", 503)
		}
	}))
	defer server.Close()
	root := t.TempDir()
	plan := Plan{Root: root, Items: []Item{item}}
	report := func(string, float64) {}
	for _, prefix := range []string{"/broken", "/missing"} {
		if plan.Install(t.Context(), server.URL+prefix, report) == nil {
			t.Fatal("accepted broken mirror")
		}
		if files, _ := os.ReadDir(root); len(files) != 0 {
			t.Fatal("left partial files")
		}
	}
	if err := plan.Install(t.Context(), server.URL+"/mirror/", report); err != nil {
		t.Fatal(err)
	}
	if err := checkDatabase(filepath.Join(root, item.ID), item.ID); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(root); len(files) != 1 {
		t.Fatal("unexpected file")
	}
}

func TestMeasureSpeed(t *testing.T) {
	pack := Release{Version: "2026.12.10"}.Packages()[0]
	archive := bytes.Repeat([]byte("PK\x03\x04"), sampleSize/4)
	server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.Header.Get("Range") != fmt.Sprintf("bytes=0-%d", sampleSize-1) {
			t.Errorf("unexpected request %s %v", req.Method, req.Header)
		}
		switch req.URL.Path {
		case "/partial/" + pack.Name:
			resp.WriteHeader(http.StatusPartialContent)
			resp.Write(archive)
		case "/full/" + pack.Name:
			resp.Header().Set("Content-Length", fmt.Sprint(2*sampleSize))
			resp.Write(archive)
			resp.(http.Flusher).Flush()
			<-req.Context().Done()
		case "/login/" + pack.Name:
			io.WriteString(resp, "<html>Sign in</html>")
		case "/empty/" + pack.Name:
		default:
			http.Error(resp, "offline", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	for _, path := range []string{"/partial/", "/full"} {
		if speed, err := MeasureSpeed(t.Context(), server.URL+path, pack.Name); err != nil || speed <= 0 {
			t.Fatal(path, speed, err)
		}
	}
	for _, path := range []string{"/empty", "/missing", "/login"} {
		if speed, err := MeasureSpeed(t.Context(), server.URL+path, pack.Name); err == nil || speed != 0 {
			t.Fatal(path, speed, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := MeasureSpeed(ctx, server.URL, pack.Name); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestSourceAddresses(t *testing.T) {
	release := Release{Version: "2026.12.10"}
	name := release.Packages()[0].Name
	for _, base := range []string{release.Base(false), release.Base(true), "https://example.test/files/"} {
		req, err := packageRequest(t.Context(), base, name)
		if err != nil || req.URL.String() != base+name {
			t.Fatal(base, req, err)
		}
	}
	for _, base := range []string{"", "https://", "ftp://host", "https://user@host", "https://host/db#one", "http://host/?secret"} {
		if _, err := packageRequest(t.Context(), base, name); err == nil {
			t.Fatal(base)
		}
	}
}

func TestLatestRelease(t *testing.T) {
	release := func(version string) map[string]any {
		var assets []map[string]any
		for index, pack := range (Release{Version: version}).Packages() {
			assets = append(assets, map[string]any{"name": pack.Name, "size": 100 + index, "state": "uploaded"})
		}
		return map[string]any{"tag_name": tagPrefix + version, "assets": assets}
	}
	server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("page") == "1" {
			resp.Header().Set("Link", `<https://example.invalid>; rel="next"`)
			draft, preview, partial := release("2027.2.1"), release("2027.1.1"), release("2026.12.30")
			draft["draft"], preview["prerelease"] = true, true
			partial["assets"] = partial["assets"].([]map[string]any)[:3]
			json.NewEncoder(resp).Encode([]any{draft, preview, partial, release("2026.12.9")})
			return
		}
		json.NewEncoder(resp).Encode([]any{release("2026.12.10"), release("2026.12.06"), release("2026.13.1")})
	}))
	defer server.Close()
	got, err := latest(t.Context(), server.URL)
	if err != nil || got.Version != "2026.12.10" || got.Packages()[3].Bytes != 103 || !strings.HasSuffix(got.Base(true), tagPrefix+got.Version+"/") {
		t.Fatal(got, err)
	}
	if plan := got.Scan(t.TempDir(), nil, nil); plan.Download != 406 {
		t.Fatal(plan.Download)
	}
	for _, invalid := range []string{"../bad.zip", "LocalizationPlus-Database-Radio-2026.12.99.zip", "LocalizationPlus-Database-Radio-../x.zip"} {
		if _, ok := ParsePackage(invalid); ok {
			t.Fatal(invalid)
		}
	}
}

func TestUpgrade(t *testing.T) {
	root := t.TempDir()
	original := Release{}.Packages()[0]
	next := Release{Version: "2026.12.10"}
	updated := next.Packages()[0]
	valid := fixture(t, "updated")
	var broken bytes.Buffer
	writer := zip.NewWriter(&broken)
	for _, name := range runtimeFiles("radio") {
		entry, _ := writer.Create("GameSub/radio/" + name)
		io.WriteString(entry, "invalid database")
	}
	writer.Close()
	server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/bad/" + updated.Name:
			resp.Write(broken.Bytes())
		case "/good/" + updated.Name:
			resp.Write(valid)
		default:
			http.NotFound(resp, req)
		}
	}))
	defer server.Close()
	install := func(plan Plan, mirror string) error {
		plan.Items = plan.Items[:1]
		return plan.Install(t.Context(), mirror, func(string, float64) {})
	}
	if err := os.WriteFile(filepath.Join(root, original.Name), fixture(t, "original"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := install(Release{}.Scan(root, nil, nil), ""); err != nil {
		t.Fatal(err)
	}
	plan := next.Scan(root, nil, nil)
	if !plan.Items[0].Update || plan.Items[0].Zip != "" || plan.Items[0].Installed != original.Version {
		t.Fatal(plan.Items[0])
	}
	if err := install(plan, server.URL+"/bad"); err == nil {
		t.Fatal("invalid database replaced working version")
	}
	if got := (Release{}).Scan(root, nil, nil).Items[0].Installed; got != original.Version {
		t.Fatal(got)
	}
	if err := install(plan, server.URL+"/good"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".old-") {
			t.Fatalf("upgrade left backup directory behind: %s", entry.Name())
		}
	}
	for _, release := range []Release{{}, next, {Version: "2026.12.06"}} {
		current := release.Scan(root, nil, nil).Items[0]
		if current.Installed != updated.Version || current.Pending() {
			t.Fatal(current)
		}
	}
	newZip := filepath.Join(root, "LocalizationPlus-Database-Radio-2027.01.02.zip")
	if err := os.WriteFile(newZip, valid, 0644); err != nil {
		t.Fatal(err)
	}
	picked := Release{}.Scan(root, nil, map[string]string{"radio": newZip}).Items[0]
	if !picked.Update || picked.Zip != newZip {
		t.Fatal(picked)
	}
}

func TestReleaseFailure(t *testing.T) {
	for _, response := range []string{"[]", "broken"} {
		server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
			fmt.Fprint(resp, response)
		}))
		_, err := latest(t.Context(), server.URL)
		server.Close()
		if err == nil {
			t.Fatal("unexpected release", response)
		}
	}
}

func TestSpaceAndLocalSelection(t *testing.T) {
	dir := t.TempDir()
	downloads := Release{}.Scan(dir, nil, nil)
	if downloads.Download != 2173654719 || downloads.Space != 2001693072+1206206184+2003592198 {
		t.Fatal(downloads.Download, downloads.Space)
	}
	pack := Release{}.Packages()[3]
	if err := os.WriteFile(filepath.Join(dir, pack.Name), []byte("corrupt"), 0644); err != nil {
		t.Fatal(err)
	}
	local := Release{}.Scan(dir, nil, nil)
	if local.Download != downloads.Download-pack.Bytes || local.Space != downloads.Space-pack.Bytes {
		t.Fatal(local.Download, local.Space)
	}
	retry := Release{}.Scan(dir, nil, map[string]string{pack.ID: ""})
	if retry.Download != downloads.Download {
		t.Fatal(retry.Download)
	}
}

func TestOriginalPackages(t *testing.T) {
	root := os.Getenv("VICESUB_TEST_DB")
	if root == "" {
		t.Skip("set VICESUB_TEST_DB to a scratch directory")
	}
	server := httptest.NewServer(http.FileServer(http.Dir("../../../resources")))
	defer server.Close()
	plan := Release{}.Scan(root, nil, nil)
	if err := plan.Install(context.Background(), server.URL, func(msg string, value float64) {
		if value == 1 {
			t.Log(msg)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !(Release{}).Scan(root, nil, nil).Ready() {
		t.Fatal("offline scan failed")
	}
}
