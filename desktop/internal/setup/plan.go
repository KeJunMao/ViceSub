package setup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"vicesub/internal/sub"
)

const versionFile = ".vicesub-version"

type Item struct {
	Pack
	Dir, Installed, Zip string
	Update, Rebuild     bool
}

func (item Item) Pending() bool {
	return item.Dir == "" || item.Update
}

type Plan struct {
	Root, Version   string
	Items           []Item
	Download, Space int64
}

func (plan Plan) Ready() bool {
	if len(plan.Items) == 0 {
		return false
	}
	for _, item := range plan.Items {
		if item.Dir == "" {
			return false
		}
	}
	return true
}

func (plan Plan) Pending() bool {
	for _, item := range plan.Items {
		if item.Pending() {
			return true
		}
	}
	return false
}

func (plan Plan) ProgressRange(index int) (float64, float64) {
	var total, before, weight int64
	for position, item := range plan.Items {
		if !item.Pending() {
			continue
		}
		size := max(1, item.Bytes)
		if position == index {
			before, weight = total, size
		}
		total += size
	}
	if total == 0 {
		return 0, 0
	}
	return float64(before) / float64(total), float64(before+weight) / float64(total)
}

func checkDatabase(dir, id string) error {
	engine, err := sub.Open(map[string]string{id: dir})
	if err != nil {
		return err
	}
	engine.Close()
	return nil
}

func installed(dirs []string, id string) (string, string, bool) {
	var selected, version string
	var rebuild bool
	for _, base := range dirs {
		if base == "" {
			continue
		}
		for _, dir := range []string{filepath.Join(base, "GameSub", id), filepath.Join(base, id)} {
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				continue
			}
			data, _ := os.ReadFile(filepath.Join(dir, versionFile))
			candidate := strings.TrimSpace(string(data))
			if versionDate(candidate).IsZero() {
				candidate = ""
			}
			if selected != "" && !versionDate(candidate).After(versionDate(version)) {
				continue
			}
			if err := checkDatabase(dir, id); err == nil {
				selected, version = dir, candidate
			} else if errors.Is(err, sub.ErrPoliceIndex) {
				rebuild = true
			}
		}
	}
	return selected, version, rebuild && selected == ""
}

func localPackages(dirs []string, version string) map[string]string {
	found := make(map[string]string)
	for _, base := range dirs {
		if base == "" {
			continue
		}
		for _, dir := range []string{base, filepath.Join(base, "resources")} {
			entries, _ := os.ReadDir(dir)
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				pack, ok := ParsePackage(entry.Name())
				if !ok || (version != "" && pack.Version != version) {
					continue
				}
				previous, _ := ParsePackage(filepath.Base(found[pack.ID]))
				if versionDate(pack.Version).After(versionDate(previous.Version)) {
					found[pack.ID] = filepath.Join(dir, entry.Name())
				}
			}
		}
	}
	return found
}

func (release Release) Scan(root string, dirs []string, imports map[string]string) Plan {
	plan := Plan{Root: root, Version: release.Version}
	dirs = append(dirs, root)
	local := localPackages(dirs, release.Version)
	var scratch int64
	for index, pack := range release.Packages() {
		item := Item{Pack: pack}
		item.Dir, item.Installed, item.Rebuild = installed(dirs, pack.ID)
		path, selected := imports[pack.ID]
		if !selected {
			path = local[pack.ID]
		}
		if file, ok := ParsePackage(filepath.Base(path)); ok && file.ID == pack.ID && (release.Version == "" || file.Version == release.Version) {
			item.Zip, item.Pack = path, file
			if stat, err := os.Stat(path); err == nil {
				item.Bytes = stat.Size()
			}
		}
		if item.Dir != "" {
			item.Update = (release.Version != "" || selected && item.Zip != "") && versionDate(item.Version).After(versionDate(item.Installed))
			if !item.Update {
				item.Zip = ""
			}
		}
		if item.Pending() {
			db := databases[index]
			ratio := max(1.0, float64(item.Bytes)/float64(db.archive))
			plan.Space += int64(float64(db.stored) * ratio)
			extra := int64(float64(db.scratch) * ratio)
			if item.Zip == "" {
				extra += item.Bytes
				plan.Download += item.Bytes
			}
			scratch = max(scratch, extra)
		}
		plan.Items = append(plan.Items, item)
	}
	plan.Space += scratch
	return plan
}
