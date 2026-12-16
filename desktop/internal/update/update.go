package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/mod/semver"
	"golang.org/x/net/html"
	"vicesub/internal/network"
)

const (
	Repository = "https://github.com/KeJunMao/ViceSub"
	feed       = Repository + "/releases/latest/download/appcast-windows_x64.xml"
	maxFeed    = 256 << 10
)

type Release struct {
	Version string
	Bytes   int64
	Notes   string
}

func stable(version string) bool {
	tag := "v" + version
	return semver.IsValid(tag) && semver.Canonical(tag) == tag && semver.Prerelease(tag) == ""
}

func (release Release) NewerThan(current string) bool {
	return stable(current) && stable(release.Version) && semver.Compare("v"+release.Version, "v"+current) > 0
}

func Latest(ctx context.Context) (Release, error) {
	return fetch(ctx, feed)
}

func fetch(ctx context.Context, address string) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Release{}, err
	}
	request.Header.Set("Cache-Control", "no-cache")
	response, err := network.Do(request)
	if err != nil {
		return Release{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("检查应用更新失败：HTTP %d", response.StatusCode)
	}
	return parse(response.Body)
}

type enclosure struct {
	URL       string `xml:"url,attr"`
	Bytes     int64  `xml:"length,attr"`
	System    string `xml:"os,attr"`
	Version   string `xml:"shortVersionString,attr"`
	Signature string `xml:"edSignature,attr"`
}

func parse(reader io.Reader) (Release, error) {
	var rss struct {
		Items []struct {
			Version     string      `xml:"shortVersionString"`
			Description string      `xml:"description"`
			Channel     string      `xml:"channel"`
			Files       []enclosure `xml:"enclosure"`
		} `xml:"channel>item"`
	}
	data, err := io.ReadAll(io.LimitReader(reader, maxFeed+1))
	if err != nil {
		return Release{}, err
	}
	if len(data) > maxFeed || xml.Unmarshal(data, &rss) != nil || len(rss.Items) != 1 || len(rss.Items[0].Files) != 1 {
		return Release{}, errors.New("更新清单无效")
	}
	item := rss.Items[0]
	file := item.Files[0]
	signature, err := base64.StdEncoding.DecodeString(file.Signature)
	expected := Repository + "/releases/download/v" + item.Version + "/vicesub-" + item.Version + "-windows-x64-setup.exe"
	if !stable(item.Version) || item.Channel != "" || file.Version != item.Version || file.System != "windows" ||
		file.URL != expected || file.Bytes <= 0 || err != nil || len(signature) != ed25519.SignatureSize {
		return Release{}, errors.New("未找到有效的 Windows 正式版安装包")
	}
	return Release{Version: item.Version, Bytes: file.Bytes, Notes: plainNotes(item.Description)}, nil
}

func plainNotes(markup string) string {
	tokens := html.NewTokenizer(strings.NewReader(markup))
	var notes strings.Builder
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(notes.String())
		case html.TextToken:
			notes.Write(tokens.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, _ := tokens.TagName()
			switch string(tag) {
			case "li":
				notes.WriteString("• ")
			case "br":
				notes.WriteByte('\n')
			}
		}
	}
}
