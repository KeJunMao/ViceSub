package sub

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	mmap "github.com/edsrzf/mmap-go"
	_ "github.com/ncruces/go-sqlite3/driver"
)

type library struct {
	kind               Kind
	bits, cap          int
	offsets            []uint32
	packed             mmap.MMap
	tracks, subs, hant *sql.DB
	podcasts           map[int]bool
}

func (lib *library) close() {
	if lib.packed != nil {
		lib.packed.Unmap()
	}
	for _, db := range []*sql.DB{lib.tracks, lib.subs, lib.hant} {
		if db != nil {
			db.Close()
		}
	}
}

func database(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	address := url.URL{Path: filepath.ToSlash(abs)}
	db, err := sql.Open("sqlite3", "file:"+address.EscapedPath()+"?mode=ro&immutable=1")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (lib *library) open(dir string) error {
	prefix, index, tracks := "", "", "tracks.sqlite"
	switch lib.kind {
	case NPC:
		index = "npc."
		tracks = "fingerprints.sqlite"
	case Police:
		prefix = "unified."
		index = prefix
	}
	var info struct {
		Bits      int `json:"frame_bits"`
		Rows      int `json:"stored_rows"`
		Cap       int
		Signature string
	}
	index = filepath.Join(dir, index+"postings.")
	data, err := os.ReadFile(index + "index.json")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &info); err != nil {
		return err
	}
	if info.Bits < 10 || info.Bits > 19 || info.Rows < 1 || info.Rows > 1<<30 || info.Cap < 1 || info.Cap > 10000 || info.Signature != "[1, 11025, 70, 512, 256]" {
		return fmt.Errorf("不支持的音频指纹格式")
	}
	lib.bits, lib.cap = info.Bits, info.Cap
	offsets, err := os.ReadFile(index + "offsets.npy")
	if err != nil {
		return err
	}
	stride := 4
	if lib.kind == Police {
		stride = 8
	}
	lib.offsets = make([]uint32, 1<<20+1)
	header := []byte("\x93NUMPY\x01\x00\x76\x00")
	if len(offsets) != 128+stride*len(lib.offsets) || !bytes.HasPrefix(offsets, header) {
		return fmt.Errorf("不支持的指纹偏移表格式")
	}
	for pos := range lib.offsets {
		lib.offsets[pos] = binary.LittleEndian.Uint32(offsets[128+stride*pos:])
		if stride == 8 && binary.LittleEndian.Uint32(offsets[128+stride*pos+4:]) != 0 {
			return fmt.Errorf("索引偏移超出范围")
		}
	}
	file, err := os.Open(index + "packed.npy")
	if err != nil {
		return err
	}
	lib.packed, err = mmap.Map(file, mmap.RDONLY, 0)
	file.Close()
	if err != nil {
		return err
	}
	if len(lib.packed) != 128+info.Rows*4 || !bytes.HasPrefix(lib.packed, header) || lib.offsets[0] != 0 ||
		!slices.IsSorted(lib.offsets) || int(lib.offsets[len(lib.offsets)-1]) != info.Rows {
		return fmt.Errorf("指纹索引与轨道不匹配")
	}
	lib.tracks, err = database(filepath.Join(dir, prefix+tracks))
	if err != nil {
		return err
	}
	lib.subs, err = database(filepath.Join(dir, prefix+"subtitles.zh-Hans.sqlite"))
	if err != nil {
		return err
	}
	if lib.kind == Radio || lib.kind == Music {
		lib.hant, err = database(filepath.Join(dir, "subtitles.zh-Hant.sqlite"))
		if err != nil {
			return err
		}
	}
	if lib.kind == Radio {
		lib.podcasts = make(map[int]bool)
		rows, err := lib.tracks.Query("SELECT n,info FROM tracks WHERE info LIKE '%podcast%'")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int
			var raw []byte
			var meta struct{ Categories []string }
			if err = rows.Scan(&id, &raw); err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &meta); err != nil {
				return err
			}
			if slices.Contains(meta.Categories, "podcast") {
				lib.podcasts[id] = true
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
	}
	_, err = lib.load(1)
	return err
}

func (lib *library) load(id int) (*Track, error) {
	track := &Track{ID: id}
	query := "SELECT id,duration,coalesce(title,'') FROM tracks WHERE n=?"
	if lib.kind == Police {
		query = "SELECT canonical_source_id,duration,'' FROM reference_sources JOIN tracks USING(n) WHERE n=?"
	}
	if err := lib.tracks.QueryRow(query, id).Scan(&track.Audio, &track.Duration, &track.Title); err != nil {
		return nil, err
	}
	const cues = "SELECT a,b,coalesce(src,''),coalesce(zh,'') FROM subtitle_cue WHERE audio_id=? ORDER BY a,b"
	for _, db := range []*sql.DB{lib.subs, lib.hant} {
		if db == nil {
			continue
		}
		rows, err := db.Query(cues, track.Audio)
		if err != nil {
			return nil, err
		}
		index := 0
		for rows.Next() {
			var cue Cue
			if err = rows.Scan(&cue.Start, &cue.End, &cue.Source, &cue.Chinese); err != nil {
				rows.Close()
				return nil, err
			}
			if db == lib.subs {
				track.Cues = append(track.Cues, cue)
			} else if index < len(track.Cues) && track.Cues[index].Start == cue.Start {
				track.Cues[index].Traditional = cue.Chinese
			}
			index++
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	return track, nil
}
