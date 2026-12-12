package setup

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestPoliceLayout(t *testing.T) {
	var blocks bytes.Buffer
	for _, delta := range [][]byte{{7, 0, 16, 0}, {5, 0, 32, 0}} {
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
	for _, offsets := range [][]uint32{{0, 0, 1, 2}, {0, 2, 1, 2}} {
		var archive bytes.Buffer
		writer := zip.NewWriter(&archive)
		for name, data := range map[string][]byte{
			"recipe.json":                                 []byte(`{"block_tracks":2}`),
			"police/unified.tracks.sqlite.zst":            sqlite,
			"police/unified.subtitles.zh-Hans.sqlite.zst": sqlite,
			"police/unified.postings.index.json":          []byte(`{"frame_bits":11,"cap":2,"source_rows":2,"stored_rows":2}`),
			"police/unified.track-postings.index.json":    []byte(`{"track_slots":3,"rows":2}`),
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
		want := []uint32{2<<11 | 2, 1<<11 | 1}
		if err != nil || len(data) != 136 || !bytes.Equal(data[128:], rawBytes(want)) {
			t.Fatal("unexpected postings", data, err)
		}
	}
}
