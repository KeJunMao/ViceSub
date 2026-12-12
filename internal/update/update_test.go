package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/project"
)

func TestStableUpgrade(t *testing.T) {
	for _, version := range []string{"0.2.9", "0.2.8", "0.3.0-rc.1", "1.0", "1.0.0+test", "invalid"} {
		if (Release{Version: version}).NewerThan("0.2.9") {
			t.Fatal(version)
		}
	}
	if !(Release{Version: "0.2.10"}).NewerThan("0.2.9") {
		t.Fatal("patch versions compared lexically")
	}
}

func TestAppcast(t *testing.T) {
	signature := base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	feedXML := `<rss xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle"><channel><item>
	<sparkle:shortVersionString>0.2.10</sparkle:shortVersionString>
	<description><![CDATA[<ul><li>改进 <strong>字幕</strong> &amp; 音频</li></ul>]]></description>
	<enclosure sparkle:shortVersionString="0.2.10" length="1024" sparkle:os="windows" sparkle:edSignature="` + signature + `"
	url="` + Repository + `/releases/download/v0.2.10/vicesub-0.2.10-windows-x64-setup.exe"/></item></channel></rss>`
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/latest" {
			http.NotFound(writer, request)
			return
		}
		fmt.Fprint(writer, feedXML)
	}))
	defer server.Close()
	release, err := fetch(t.Context(), server.URL+"/latest")
	if err != nil || release != (Release{Version: "0.2.10", Bytes: 1024, Notes: "• 改进 字幕 & 音频"}) {
		t.Fatal(release, err)
	}
	if _, err := fetch(t.Context(), server.URL); err == nil {
		t.Fatal("accepted 404")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := fetch(ctx, server.URL+"/latest"); err == nil {
		t.Fatal("ignored cancellation")
	}
	for _, invalid := range []string{
		"<rss>", strings.Repeat(" ", maxFeed) + feedXML,
		strings.ReplaceAll(feedXML, "0.2.10", "0.2.10-beta"),
		strings.ReplaceAll(feedXML, signature, ""),
		strings.ReplaceAll(feedXML, "1024", "0"),
		strings.ReplaceAll(feedXML, "windows", "macos"),
		strings.ReplaceAll(feedXML, Repository, "https://example.com"),
		strings.ReplaceAll(feedXML, "</item>", "<sparkle:channel>test</sparkle:channel></item>"),
	} {
		if _, err := parse(strings.NewReader(invalid)); err == nil {
			t.Error("accepted invalid feed")
		}
	}
}

func TestPublishedFeed(t *testing.T) {
	dir := os.Getenv("VICESUB_RELEASE_DIR")
	if dir == "" {
		t.Skip("set VICESUB_RELEASE_DIR to verify a signed release")
	}
	config, err := project.Load("../../app")
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	manifest := read("appcast-windows_x64.xml")
	release, err := parse(strings.NewReader(string(manifest)))
	if err != nil || release.Version != config.Version || release.Notes == "" || config.UpdatesAutomatic() {
		t.Fatalf("unexpected release %q or schedule: %v", release.Version, err)
	}
	var rss struct {
		File struct {
			Signature string `xml:"edSignature,attr"`
			SHA256    string `xml:"sha256,attr"`
			Arguments string `xml:"installerArguments,attr"`
		} `xml:"channel>item>enclosure"`
	}
	if err := xml.Unmarshal(manifest, &rss); err != nil {
		t.Fatal(err)
	}
	name := "vicesub-" + config.Version + "-windows-x64-setup.exe"
	data := read(name)
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	if rss.File.Arguments != "/S /RELAUNCH" || release.Bytes != int64(len(data)) || rss.File.SHA256 != hash ||
		strings.TrimSpace(string(read(name+".sha256"))) != hash+"  "+name {
		t.Fatal("installer arguments, size or checksum mismatch")
	}
	key, err := base64.StdEncoding.DecodeString(config.Updates.Key)
	if err != nil || len(key) != ed25519.PublicKeySize {
		t.Fatal("invalid update public key")
	}
	signature, err := base64.StdEncoding.DecodeString(rss.File.Signature)
	if err != nil || !ed25519.Verify(key, data, signature) {
		t.Fatal("installer signature mismatch")
	}
}
