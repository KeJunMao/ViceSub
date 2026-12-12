package setup

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestPolicePeaks(t *testing.T) {
	var peaks policePeaks
	for _, value := range []uint32{
		63<<20 | 235<<12 | 2,
		64<<20 | 10<<12 | 2,
		1<<20 | 64<<12 | 62<<6 | 3,
		1<<20 | 64<<12 | 4<<6 | 3,
		4<<20 | 62<<12 | 2<<6 | 2,
		5<<20 | 2<<12 | 1<<6 | 2,
		6<<20 | 236<<12 | 4,
	} {
		peaks.include(value)
	}
	want := []uint16{17, 1<<8 | 64, 4<<8 | 62, 4<<8 | 68, 6<<8 | 64, 7<<8 | 3, 63<<8 | 235}
	if got := peaks.appendTo([]uint16{17}); !slices.Equal(got, want) {
		t.Fatal("unexpected sorted reference peaks", got)
	}
}

func TestPoliceLayout(t *testing.T) {
	var blocks bytes.Buffer
	for _, values := range [][]uint32{
		{1<<20 | 7, 2<<20 | 8, 6<<20 | 8, 8<<20 | 9, 12<<20 | 9},
		{2<<20 | 5, 16<<20 | 8, 16<<20 | 9},
	} {
		delta := make([]byte, 4*len(values))
		var previous uint32
		for index, value := range values {
			value |= 48 << 12
			for plane := range 4 {
				delta[plane*len(values)+index] = byte((value - previous) >> (plane * 8))
			}
			previous = value
		}
		var compressed bytes.Buffer
		writer := zlib.NewWriter(&compressed)
		if _, err := writer.Write(delta); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		blocks.Write(binary.LittleEndian.AppendUint32(nil, uint32(compressed.Len())))
		blocks.Write(compressed.Bytes())
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	sqlite := encoder.EncodeAll([]byte("fixture"), nil)
	for _, offsets := range [][]uint32{{0, 0, 5, 8}, {0, 6, 5, 8}} {
		var archive bytes.Buffer
		writer := zip.NewWriter(&archive)
		for name, data := range map[string][]byte{
			"recipe.json":                                 []byte(`{"block_tracks":2}`),
			"police/unified.tracks.sqlite.zst":            sqlite,
			"police/unified.subtitles.zh-Hans.sqlite.zst": sqlite,
			"police/unified.postings.index.json":          []byte(`{"frame_bits":11,"maximum_track":2,"cap":2,"source_rows":8,"stored_rows":2}`),
			"police/unified.track-postings.index.json":    []byte(`{"track_slots":3,"rows":8}`),
			"police/unified.track-postings.offsets.npy":   append(make([]byte, 128), rawBytes(offsets)...),
			"police/unified.track-postings.delta.zlib":    blocks.Bytes(),
		} {
			entry, err := writer.Create("GameSub/.distribution/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		reader, err := zip.NewReader(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		err = police(t.Context(), reader, dir, func(float64) {})
		if offsets[1] > offsets[2] {
			if err == nil {
				t.Fatal("accepted decreasing track offsets")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "unified.postings.packed.npy"))
		want := []uint32{2<<11 | 2, 1<<11 | 1, 1<<11 | 8, 1<<11 | 12}
		if err != nil || len(data) != 128+4*len(want) || !bytes.Equal(data[128:], rawBytes(want)) {
			t.Fatal("unexpected postings", data, err)
		}
		for name, expected := range map[string][]byte{
			"peak-offsets": rawBytes([]uint32{0, 0, 5, 7}),
			"peaks":        rawBytes([]uint16{1<<8 | 48, 8<<8 | 48, 12<<8 | 48, 17<<8 | 48, 21<<8 | 48, 2<<8 | 48, 7<<8 | 48}),
		} {
			data, err := os.ReadFile(filepath.Join(dir, "unified.postings."+name+".npy"))
			if err != nil || len(data) != 128+len(expected) || !bytes.Equal(data[128:], expected) {
				t.Fatal("unexpected peak index", name, data, err)
			}
		}
		data, err = os.ReadFile(filepath.Join(dir, "unified.postings.index.json"))
		var fields map[string]int
		if err != nil || json.Unmarshal(data, &fields) != nil || fields["stored_rows"] != len(want) ||
			fields["prefix_frames"] != 24 || fields["peak_frames"] != 64 || fields["skipped_hot_hashes"] != 1 || fields["source_rows"] != 8 {
			t.Fatal("incorrect prefix index metadata", string(data), err)
		}
	}
}

func TestPoliceRebuild(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "police")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	pack := Release{}.Packages()[3]
	if err := os.WriteFile(filepath.Join(dir, versionFile), []byte(pack.Version), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unified.postings.index.json"), []byte(`{"frame_bits":10,"prefix_frames":24}`), 0644); err != nil {
		t.Fatal(err)
	}
	item := Release{}.Scan(root, nil, nil).Items[3]
	if !item.Rebuild || !item.Pending() || item.Dir != "" {
		t.Fatal("incompatible index accepted", item)
	}
	path := filepath.Join(root, pack.Name)
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if local := (Release{}).Scan(root, nil, nil).Items[3]; local.Zip != path || !local.Rebuild {
		t.Fatal("same-version package not selected for rebuild", local)
	}
}
