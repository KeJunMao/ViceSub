package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"vicesub/internal/network"
)

const (
	repository = "liusihang/Veyra-LocalizationPlus"
	releases   = "https://api.github.com/repos/" + repository + "/releases"
	tagPrefix  = "localizationplus-db-"
	fallback   = "2026.12.7"
)

var databases = []struct {
	id, name                 string
	archive, stored, scratch int64
}{
	{"radio", "Radio", 36_241_317, 63_877_183, 0},
	{"music", "Music", 50_673_095, 73_974_381, 0},
	{"npc", "NPC", 83_148_109, 177_108_509, 0},
	{"police", "Police", 2_003_592_198, 1_686_732_999, 1_206_206_184},
}

type Pack struct {
	ID, Name, Version string
	Bytes             int64
}

func (pack Pack) Title() string {
	switch pack.ID {
	case "radio":
		return "电台与播客"
	case "music":
		return "歌曲与歌词"
	case "npc":
		return "路人对白"
	case "police":
		return "警用电台"
	}
	return pack.ID
}

type Release struct {
	Version string
	sizes   map[string]int64
}

func (release Release) Base(mirror bool) string {
	version := release.Version
	if version == "" {
		version = fallback
	}
	base := "https://github.com/" + repository + "/releases/download/" + tagPrefix + version + "/"
	if mirror {
		return "https://ghfast.top/" + base
	}
	return base
}

func (release Release) Packages() []Pack {
	version := release.Version
	if version == "" {
		version = fallback
	}
	packs := make([]Pack, 0, len(databases))
	for _, db := range databases {
		size := release.sizes[db.id]
		if size == 0 {
			size = db.archive
		}
		packs = append(packs, Pack{db.id, "LocalizationPlus-Database-" + db.name + "-" + version + ".zip", version, size})
	}
	return packs
}

func versionDate(version string) time.Time {
	date, _ := time.Parse("2006.1.2", version)
	return date
}

func ParsePackage(name string) (Pack, bool) {
	for _, db := range databases {
		prefix := "LocalizationPlus-Database-" + db.name + "-"
		if len(name) <= len(prefix)+4 || !strings.EqualFold(name[:len(prefix)], prefix) || !strings.EqualFold(name[len(name)-4:], ".zip") {
			continue
		}
		version := name[len(prefix) : len(name)-4]
		if !versionDate(version).IsZero() {
			return Pack{db.id, name, version, db.archive}, true
		}
	}
	return Pack{}, false
}

type githubRelease struct {
	Tag        string `json:"tag_name"`
	Draft      bool
	Prerelease bool
	Assets     []struct {
		Name, State string
		Size        int64
	}
}

func Latest(ctx context.Context) (Release, error) {
	return latest(ctx, releases)
}

func latest(ctx context.Context, endpoint string) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var best Release
	for page := 1; ; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=100&page=%d", endpoint, page), nil)
		if err != nil {
			return Release{}, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "ViceSub")
		resp, err := network.Do(req)
		if err != nil {
			return Release{}, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return Release{}, fmt.Errorf("GitHub · %s", resp.Status)
		}
		var entries []githubRelease
		err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&entries)
		resp.Body.Close()
		if err != nil {
			return Release{}, err
		}
		for _, entry := range entries {
			version, ok := strings.CutPrefix(entry.Tag, tagPrefix)
			if !ok || entry.Draft || entry.Prerelease || !versionDate(version).After(versionDate(best.Version)) {
				continue
			}
			candidate := Release{Version: version, sizes: make(map[string]int64)}
			for _, pack := range candidate.Packages() {
				for _, asset := range entry.Assets {
					if asset.Name == pack.Name && asset.Size > 0 && asset.Size <= 8<<30 && (asset.State == "" || asset.State == "uploaded") {
						candidate.sizes[pack.ID] = asset.Size
					}
				}
			}
			if len(candidate.sizes) == len(databases) {
				best = candidate
			}
		}
		if !strings.Contains(resp.Header.Get("Link"), `rel="next"`) {
			break
		}
	}
	if best.Version == "" {
		return Release{}, fmt.Errorf("没有找到包含四个 ZIP 的正式数据库版本")
	}
	return best, nil
}
