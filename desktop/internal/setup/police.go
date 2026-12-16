package setup

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"unsafe"

	"github.com/klauspost/compress/zstd"
	"vicesub/internal/sub"
)

func policePrefix(value uint32) bool {
	frame, delay := value>>20, value&63
	return frame+delay <= sub.PolicePrefixFrames
}

type policePeaks [sub.PolicePeakFrames][4]uint64

func (peaks *policePeaks) add(frame, bin int) {
	if frame < len(peaks) && bin >= 3 && bin <= 235 {
		peaks[frame][bin/64] |= 1 << (bin % 64)
	}
}

func (peaks *policePeaks) include(value uint32) {
	frame := int(value >> 20)
	source, target := sub.FingerprintBins(value)
	peaks.add(frame, source)
	peaks.add(frame+int(value&63), target)
}

func (peaks *policePeaks) appendTo(dst []uint16) []uint16 {
	for frame, band := range peaks {
		for block, mask := range band {
			for ; mask != 0; mask &= mask - 1 {
				dst = append(dst, uint16(frame<<8|block<<6|bits.TrailingZeros64(mask)))
			}
		}
	}
	return dst
}

func savePoliceIndex(dir string, original json.RawMessage, rows uint64, skipped uint32) error {
	var fields map[string]any
	if err := json.Unmarshal(original, &fields); err != nil {
		return err
	}
	fields["stored_rows"] = rows
	fields["skipped_hot_hashes"] = skipped
	fields["prefix_frames"] = sub.PolicePrefixFrames
	fields["peak_frames"] = sub.PolicePeakFrames
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "unified.postings.index.json"), data, 0644)
}

func rawBytes[Word uint16 | uint32 | uint64](words []Word) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(words))), len(words)*int(unsafe.Sizeof(Word(0))))
}

func saveArray[Word uint16 | uint32 | uint64](dir, name string, words []Word) error {
	file, err := os.Create(filepath.Join(dir, "unified.postings."+name+".npy"))
	if err != nil {
		return err
	}
	header := fmt.Sprintf("{'descr': '<u%d', 'fortran_order': False, 'shape': (%d,), }", unsafe.Sizeof(Word(0)), len(words))
	_, err = fmt.Fprintf(file, "\x93NUMPY\x01\x00\x76\x00%-117s\n", header)
	if err == nil {
		_, err = file.Write(rawBytes(words))
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

func police(ctx context.Context, archive *zip.Reader, dir string, progress func(float64)) error {
	open := func(name string) (io.ReadCloser, error) {
		return archive.Open("GameSub/.distribution/police/unified." + name)
	}
	var recipe struct {
		Block int `json:"block_tracks"`
	}
	var original json.RawMessage
	var index struct {
		Bits   int    `json:"frame_bits"`
		Tracks int    `json:"maximum_track"`
		Source uint32 `json:"source_rows"`
		Stored uint32 `json:"stored_rows"`
		Cap    uint32
	}
	var meta struct {
		Slots int    `json:"track_slots"`
		Rows  uint32 `json:"rows"`
	}
	for name, target := range map[string]any{
		"recipe.json":                              &recipe,
		"police/unified.postings.index.json":       &original,
		"police/unified.track-postings.index.json": &meta,
	} {
		file, err := archive.Open("GameSub/.distribution/" + name)
		if err != nil {
			return err
		}
		err = json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(target)
		file.Close()
		if err != nil {
			return err
		}
	}
	if err := json.Unmarshal(original, &index); err != nil {
		return err
	}
	if recipe.Block < 1 || recipe.Block > 4096 || index.Bits < 10 || index.Bits > 12 ||
		meta.Slots < 2 || meta.Slots > 1<<(32-index.Bits) || index.Tracks != meta.Slots-1 || meta.Rows != index.Source || meta.Rows > 1<<30 ||
		index.Stored == 0 || index.Stored > min(meta.Rows, 1<<29) || index.Cap == 0 {
		return fmt.Errorf("不支持的警频索引格式")
	}
	for index, name := range []string{"tracks.sqlite", "subtitles.zh-Hans.sqlite"} {
		input, err := open(name + ".zst")
		if err != nil {
			return err
		}
		decoder, err := zstd.NewReader(input, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(512<<20))
		if err == nil {
			err = writeFile(ctx, filepath.Join(dir, "unified."+name), decoder, 2<<30)
			decoder.Close()
		}
		input.Close()
		if err != nil {
			return err
		}
		progress(0.07 * float64(index+1))
	}
	offsets := make([]uint32, meta.Slots+1)
	offsetFile, err := open("track-postings.offsets.npy")
	if err != nil {
		return err
	}
	_, err = io.CopyN(io.Discard, offsetFile, 128)
	if err == nil {
		_, err = io.ReadFull(offsetFile, rawBytes(offsets))
	}
	offsetFile.Close()
	if err != nil || offsets[0] != 0 || offsets[meta.Slots] != meta.Rows || !slices.IsSorted(offsets) {
		return fmt.Errorf("警频轨道偏移错误")
	}
	input, err := open("track-postings.delta.zlib")
	if err != nil {
		return err
	}
	defer input.Close()
	flat, err := os.CreateTemp(dir, "tracks-*")
	if err != nil {
		return err
	}
	defer os.Remove(flat.Name())
	defer flat.Close()
	counts := make([]uint32, 1<<20)
	prefix := make([]uint32, len(counts))
	reader := bufio.NewReaderSize(input, 256<<10)
	var compressed, planes []byte
	var values []uint32
	for base := 0; base < meta.Slots; base += recipe.Block {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		end := min(meta.Slots, base+recipe.Block)
		size := int(offsets[end] - offsets[base])
		var length uint32
		if err = binary.Read(reader, binary.LittleEndian, &length); err != nil {
			return err
		}
		if size > 8<<20 || length > 64<<20 {
			return fmt.Errorf("警频数据块过大")
		}
		compressed = resize(compressed, int(length))
		if _, err = io.ReadFull(reader, compressed); err != nil {
			return err
		}
		block, err := zlib.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return err
		}
		planes = resize(planes, size*4)
		_, err = io.ReadFull(block, planes)
		if err == nil {
			if _, endErr := block.Read(make([]byte, 1)); endErr != io.EOF {
				err = fmt.Errorf("警频数据块格式异常")
			}
		}
		block.Close()
		if err != nil {
			return err
		}
		values = resize(values, size)
		for track := base; track < end; track++ {
			start, stop := offsets[track]-offsets[base], offsets[track+1]-offsets[base]
			var value uint32
			for pos := int(start); pos < int(stop); pos++ {
				value += uint32(planes[pos]) | uint32(planes[size+pos])<<8 | uint32(planes[2*size+pos])<<16 | uint32(planes[3*size+pos])<<24
				if value>>20 >= 1<<index.Bits {
					return fmt.Errorf("警频帧号超出范围")
				}
				counts[value&0xfffff]++
				if policePrefix(value) {
					prefix[value&0xfffff]++
				}
				values[pos] = value
			}
		}
		if _, err = flat.Write(rawBytes(values)); err != nil {
			return err
		}
		if base%8192 == 0 {
			progress(.14 + .48*float64(end)/float64(meta.Slots))
		}
	}
	if _, err = flat.Seek(0, io.SeekStart); err != nil {
		return err
	}
	indices := make([]uint64, len(counts)+1)
	var stored, skipped uint32
	for key, count := range counts {
		indices[key+1] = indices[key]
		if count <= index.Cap {
			indices[key+1] += uint64(count)
			stored += count
		} else if prefix[key] > 0 && prefix[key] <= index.Cap {
			indices[key+1] += uint64(prefix[key])
		} else {
			skipped++
		}
	}
	if stored != index.Stored || indices[len(counts)] > 1<<29 {
		return fmt.Errorf("警频指纹行数不符")
	}
	if err = savePoliceIndex(dir, original, indices[len(counts)], skipped); err != nil {
		return err
	}
	if err = saveArray(dir, "counts", counts); err != nil {
		return err
	}
	if err = saveArray(dir, "offsets", indices); err != nil {
		return err
	}
	packed := make([]uint32, indices[len(counts)])
	peakOffsets := make([]uint32, meta.Slots+1)
	peaks := make([]uint16, 0, min(int(meta.Rows), meta.Slots*48))
	for base := 0; base < meta.Slots; base += recipe.Block {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		end := min(meta.Slots, base+recipe.Block)
		values = resize(values, int(offsets[end]-offsets[base]))
		if _, err = io.ReadFull(flat, rawBytes(values)); err != nil {
			return err
		}
		for track := base; track < end; track++ {
			var unique policePeaks
			for _, value := range values[offsets[track]-offsets[base] : offsets[track+1]-offsets[base]] {
				key := value & 0xfffff
				if counts[key] > index.Cap && (prefix[key] > index.Cap || !policePrefix(value)) {
					continue
				}
				packed[indices[key]] = uint32(track)<<index.Bits | value>>20
				indices[key]++
				unique.include(value)
			}
			peaks = unique.appendTo(peaks)
			peakOffsets[track+1] = uint32(len(peaks))
		}
		if base%8192 == 0 {
			progress(.62 + .35*float64(end)/float64(meta.Slots))
		}
	}
	if err = saveArray(dir, "peak-offsets", peakOffsets); err != nil {
		return err
	}
	if err = saveArray(dir, "peaks", peaks); err != nil {
		return err
	}
	return saveArray(dir, "packed", packed)
}

func resize[Value any](buffer []Value, size int) []Value {
	if cap(buffer) < size {
		return make([]Value, size+size/4)[:size]
	}
	return buffer[:size]
}
