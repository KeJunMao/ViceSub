import argparse
from bisect import bisect_left
from collections import Counter, defaultdict
from compression import zstd
from contextlib import closing, contextmanager
import ctypes as ct
from itertools import groupby
import json
from pathlib import Path
import shutil
import sqlite3
import struct
import tempfile
import zipfile


NPC, OFFICER, CENTRAL, HELI, AVIATION, OFFICER_RADIO, RADIO, MUSIC = range(8)
BLOCK = 1 << 18
MISSING = 0xFFFFFFFF
MASK = 0x1FFFFFFF
HEADER = struct.Struct("<8s8I")
MAGIC = b"VSNAT03\0"
BANK = struct.Struct("<8IQ")
ENTRY = struct.Struct("<II")
PROGRAM = struct.Struct("<6I")
STEM, PODCAST, SPEECH = range(3)
STATIONS = {
    "Afrobank FM": "afrobank_fm", "Back Country Radio": "back_country",
    "Circoloco Records Radio": "circoloco", "Cocoteo FM": "cocoteo_fm",
    "Dirty South Classics": "dirty_south_classics", "Emotion 98.3": "emotion",
    "Flash FM": "flash_fm", "Gloriana Blues Radio": "gloriana_blues",
    "Honey FM": "honey_fm", "Kaleidoscope FM": "kaleidoscope_fm",
    "Leonida Jazz Radio": "leonida_jazz_radio", "Radio La Ola": "la_ola",
    "Stockyard FM": "stockyard_fm", "Symphony FM": "symphony_fm",
    "The Chamber 106.6": "the_chamber", "The Wipe Talk Radio": "the_wipe",
    "V-Rock": "v_rock", "Vice City Rap Radio": "vcrr", "Vice City FM": "vice_city_fm",
    "WKTT Talk Radio": "wktt",
}


def local_archives(folder):
    archives = {}
    for kind in ("Music", "Radio", "NPC", "Police"):
        matches = sorted(folder.glob(f"*-{kind}-*.zip"))
        if len(matches) != 1:
            raise ValueError(f"Expected one {kind} archive in {folder}, got {len(matches)}")
        archives[kind] = matches[0]
    return archives


@contextmanager
def member(source, kind, name):
    if isinstance(source, dict):
        with source[name].open("rb") as stream:
            yield stream
        return
    with zipfile.ZipFile(source) as archive:
        if kind == "Police":
            prefix = "" if name == "police-metadata" else "unified."
            path = f"GameSub/.distribution/police/{prefix}{name}.sqlite.zst"
        else:
            path = f"GameSub/{kind.lower()}/{name}.sqlite"
        with archive.open(path) as stream:
            yield stream


@contextmanager
def database(resources, kind, name):
    source = resources[kind]
    local = isinstance(source, dict) and source[name].suffix == ".sqlite"
    location = source[name].absolute().as_uri() + "?mode=ro&immutable=1" if local else ":memory:"
    with closing(sqlite3.connect(location, uri=local)) as db:
        if not local:
            with member(source, kind, name) as stream:
                db.deserialize(zstd.decompress(stream.read()) if kind == "Police" else stream.read())
        db.execute("PRAGMA trusted_schema=OFF")
        db.execute("PRAGMA query_only=ON")
        yield db


class Blocks:
    def __init__(self, output):
        self.output = output
        self.offsets = [0]
        self.pending = bytearray()
        self.scratch = ct.create_string_buffer(BLOCK * 2)
        self.lib = ct.WinDLL("cabinet.dll", use_last_error=True)
        self.handle = ct.c_void_p()
        if not self.lib.CreateCompressor(2, None, ct.byref(self.handle)):
            raise ct.WinError(ct.get_last_error())

    def flush(self):
        if not self.pending:
            return
        count = ct.c_size_t()
        if not self.lib.Compress(self.handle, bytes(self.pending), ct.c_size_t(len(self.pending)),
                                 self.scratch, ct.c_size_t(len(self.scratch)), ct.byref(count)):
            raise ct.WinError(ct.get_last_error())
        self.output.write(self.scratch.raw[:count.value])
        self.offsets.append(self.output.tell())
        self.pending.clear()

    def append(self, data):
        if len(data) > BLOCK:
            raise ValueError(f"Recording exceeds {BLOCK} bytes")
        if len(self.pending) + len(data) > BLOCK:
            self.flush()
        address = (len(self.offsets) - 1) * BLOCK + len(self.pending)
        if address >= MISSING:
            raise OverflowError("Catalog exceeds the 32-bit address space")
        self.pending.extend(data)
        return address

    def close(self):
        self.lib.CloseCompressor(self.handle)


def encode(cues, kind):
    if not 1 <= len(cues) <= 4096:
        raise ValueError("Unsupported cue count")
    data = bytearray(struct.pack("<BBH", kind, 0, len(cues)))
    for start, end, original, translation in cues:
        source = (original or "").strip().encode()
        chinese = (translation or "").strip().encode()
        begin_ms, end_ms = round(start * 1000), round(end * 1000)
        if (not 0 <= begin_ms < end_ms or b"\0" in source + chinese
                or max(len(source), len(chinese)) >= 2048):
            raise ValueError("Invalid cue")
        data.extend(struct.pack("<IIHH", begin_ms, end_ms, len(chinese), len(source)))
        data.extend(chinese)
        data.extend(source)
    return data


def joaat(name):
    value = 0
    for byte in name.lower().encode():
        value = (value + byte) * 1025 & MISSING
        value ^= value >> 6
    value = value * 9 & MISSING
    return (value ^ (value >> 11)) * 32769 & MISSING


def voice_banks(resources):
    candidates = defaultdict(set)
    with database(resources, "NPC", "fingerprints") as db:
        for raw, in db.execute("SELECT info FROM tracks"):
            info = json.loads(raw)
            for voice in info.get("voice_hashes") or ():
                candidates[int(voice, 16)].add(int(info["bank"], 16))
    return {key: next(iter(offsets)) for key, offsets in candidates.items() if key and len(offsets) == 1}


def program_stations(info):
    stations = {ref.get("station") for ref in info["refs"]}
    names = {f"radio_{STATIONS[station]}" for station in stations if station in STATIONS}
    if not names:
        names = info.get("radio_config_keys") or [""]
    return sorted({joaat(name) for name in names})


def program_info(game, asset, info):
    offset = int(asset.split("_")[1], 16)
    game.seek(offset)
    magic, flags, count, size = struct.unpack("<4I", game.read(16))
    stream = int(asset.split("_")[3], 16) if info["layout"] == "stem" else int(info["stream_id"], 16)
    if magic != 0x54414441 or count > 65535 or not 24 <= size <= 4 * 1024 * 1024:
        raise ValueError(f"Invalid radio bank for {asset}")
    if info["layout"] == "stem":
        if flags != 0xff250001 or count != 2 or size not in (64, 72):
            raise ValueError(f"Unexpected stem header for {asset}")
        header = struct.unpack("<10I", game.read(40))
        if header[5] & MASK != stream or header[7] >> 24 != 0x48 or header[9] >> 24 != 0x55:
            raise ValueError(f"Invalid stem descriptor for {asset}")
        signature = header[1] ^ header[3] ^ header[8] ^ header[9]
        game.seek(offset + (header[6] & 0xfffffff))
        recorded, samples, _, rate, _, channels = struct.unpack_from("<IIHHBB", game.read(28), 12)
        if recorded & MASK != stream or channels not in (1, 2) or not rate:
            raise ValueError(f"Invalid program format for {asset}")
        mode = PODCAST if "podcast" in info.get("categories", ()) else STEM
    else:
        if flags != 0xff020001:
            raise ValueError(f"Unexpected speech header for {asset}")
        directory = game.read(size - 16)
        entries = struct.unpack_from(f"<{count}I", directory)
        index = info["stream_index"]
        if entries[index] & MASK != stream:
            raise ValueError(f"Invalid speech stream for {asset}")
        pos = count * 4 + sum(value >> 29 for value in entries[:index]) * 8
        chunks = struct.unpack_from(f"<{entries[index] >> 29}Q", directory, pos)
        descriptor = next(value for value in chunks if value >> 56 == 0x76)
        game.seek(offset + (descriptor & 0xfffffff))
        samples, _, rate = struct.unpack("<IIH", game.read(10))
        channels, signature, mode = 1, 0, SPEECH
    duration = round(samples * 1000 / (rate * channels))
    return stream, signature, duration, program_stations(info), mode


def media(resources, audio):
    candidates = defaultdict(set)
    radio = {}
    with database(resources, "Music", "tracks") as db:
        for asset, raw in db.execute("SELECT id,info FROM tracks"):
            for key in (asset, json.loads(raw).get("game_recording", {}).get("sound_hash")):
                if key and len(key) == 8 and int(key, 16):
                    candidates[int(key, 16)].add(asset)
    with database(resources, "Radio", "tracks") as db, audio.open("rb") as game:
        for asset, raw in db.execute("SELECT id,info FROM tracks"):
            info = json.loads(raw)
            if info.get("layout") in ("speech", "stem"):
                radio[asset] = program_info(game, asset, info)
    hashes = defaultdict(list)
    for key, matches in candidates.items():
        if len(matches) == 1:
            hashes[next(iter(matches))].append(key)
    return hashes, radio


def read_banks(audio, offsets):
    banks = {}
    streams = {}
    base = 0
    with audio.open("rb") as game:
        for offset in sorted(offsets):
            game.seek(offset)
            magic, flags, count, size = struct.unpack("<4I", game.read(16))
            if magic != 0x54414441 or flags != 0xFF020001 or not 0 < count <= 65535 or size < 24 + count * 4:
                raise ValueError(f"Unsupported audio bank at {offset:x}")
            values = struct.unpack(f"<{count}I", game.read(count * 4))
            key = count, size, values[0], values[count // 2], values[-1], *struct.unpack("<2I", game.read(8))
            if key in banks:
                raise ValueError(f"Indistinguishable banks {offset:x} and {banks[key][1]:x}")
            banks[key] = base, offset
            ids = [value & MASK for value in values]
            if ids != sorted(ids):
                raise ValueError(f"Unsorted bank at {offset:x}")
            streams[offset] = base, ids
            base += count
    return banks, streams, base


def slot_for(asset, streams):
    _, bank, *suffix = asset.split("_")
    offset = int(bank, 16)
    base, ids = streams[offset]
    index = None
    if suffix[-1].startswith("s"):
        index = int(suffix.pop()[1:])
    stream = int(suffix[-1], 16)
    if index is None:
        index = bisect_left(ids, stream)
        if index + 1 < len(ids) and ids[index + 1] == stream:
            raise ValueError(f"Missing index for duplicate stream {asset}")
    if index < 0 or index >= len(ids) or ids[index] != stream:
        raise ValueError(f"Recording not found in audio.rpf: {asset}")
    return base + index, stream


def police_group(variant):
    if variant.startswith("central_"):
        return CENTRAL
    if variant.startswith("heli_"):
        return HELI
    if variant.startswith("aviation_"):
        return AVIATION
    return OFFICER


def is_officer_radio(info):
    return (info.get("metadata_status") == "verified_speech_context"
            and info.get("confirmed", {}).get("speech_context_name", "").startswith("dispatch_"))


def officer_calls(resources, candidates):
    with tempfile.TemporaryDirectory() as folder:
        path = Path(folder) / "police-metadata.sqlite"
        with member(resources["Police"], "Police", "police-metadata") as compressed:
            with zstd.open(compressed) as stream, path.open("wb") as output:
                shutil.copyfileobj(stream, output, 1024 * 1024)
        with closing(sqlite3.connect(path.as_uri() + "?mode=ro&immutable=1", uri=True)) as db:
            db.execute("PRAGMA trusted_schema=OFF")
            for asset in sorted(candidates):
                row = db.execute("SELECT metadata_json FROM audio_metadata WHERE asset_id=?", (asset,)).fetchone()
                if row and is_officer_radio(json.loads(row[0])):
                    yield asset


def prepare(resources, audio):
    hashes, radio = media(resources, audio)
    voices = voice_banks(resources)
    groups = {}
    overrides = {}
    officers = set()
    aliases = defaultdict(list)
    with database(resources, "Police", "tracks") as db:
        for variant, asset, canonical in db.execute(
                "SELECT variant,source_asset_id,canonical_source_id FROM reference_sources"):
            bank = int(asset.split("_")[1], 16)
            category = police_group(variant)
            if category == AVIATION:
                overrides[asset] = AVIATION
            elif category == OFFICER:
                officers.add(asset)
            groups[bank] = OFFICER if category == AVIATION else category
            if asset != canonical:
                aliases[canonical].append(asset)
    overrides.update(dict.fromkeys(officer_calls(resources, officers), OFFICER_RADIO))
    offsets = set(groups) | {int(asset.split("_")[1], 16) for asset, row in radio.items() if row[-1] == SPEECH}
    with database(resources, "NPC", "subtitles.zh-Hans") as db:
        offsets.update(int(row[0].split("_")[1], 16) for row in db.execute(
            "SELECT DISTINCT audio_id FROM subtitle_cue"))
    banks, streams, count = read_banks(audio, offsets)
    ordinals = {offset: pos for pos, (_, (_, offset)) in enumerate(sorted(banks.items()))}
    voices = {key: ordinals[offset] for key, offset in voices.items() if offset in ordinals}
    return banks, streams, count, groups, aliases, hashes, radio, voices, overrides


def build(resources, audio, output):
    print("Reading radio, voice and dispatch metadata...", flush=True)
    banks, streams, count, groups, aliases, hashes, radio, voices, overrides = prepare(resources, audio)
    slots = bytearray(b"\xff" * (count * ENTRY.size))
    for base, ids in streams.values():
        for index, stream in enumerate(ids):
            ENTRY.pack_into(slots, (base + index) * ENTRY.size, stream, MISSING)
    tracks = {}
    programs = []
    counts = Counter()
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryFile() as compressed, closing(Blocks(compressed)) as blocks:
        for name, kind in (("NPC", NPC), ("Police", OFFICER), ("Radio", RADIO), ("Music", MUSIC)):
            with database(resources, name, "subtitles.zh-Hans") as db:
                rows = db.execute("SELECT audio_id,a,b,src,zh FROM subtitle_cue ORDER BY audio_id,a,b")
                for asset, group in groupby(rows, key=lambda row: row[0]):
                    cues = [row[1:] for row in group]
                    if kind == RADIO and asset not in radio:
                        continue
                    if kind == MUSIC and asset not in hashes:
                        continue
                    if kind == MUSIC or kind == RADIO:
                        address = blocks.append(encode(cues, kind))
                        for key in hashes.get(asset, ()):
                            tracks[key] = address
                        counts[kind] += 1
                        if kind == MUSIC:
                            continue
                        stream, signature, duration, stations, mode = radio[asset]
                        programs.extend((stream, signature, duration, station, mode, address) for station in stations)
                        if mode != SPEECH:
                            continue
                    for key in (asset, *aliases.get(asset, ())):
                        slot, stream = slot_for(key, streams)
                        if ENTRY.unpack_from(slots, slot * ENTRY.size)[1] != MISSING:
                            continue
                        category = kind
                        if kind == OFFICER:
                            category = overrides.get(key, groups[int(key.split("_")[1], 16)])
                        if kind != RADIO:
                            address = blocks.append(encode(cues, category))
                            counts[category] += 1
                        ENTRY.pack_into(slots, slot * ENTRY.size, stream | (category << 29), address)
            print(name, dict(counts), flush=True)
        blocks.flush()
        with tempfile.NamedTemporaryFile(dir=output.parent, delete_on_close=False) as result:
            result.write(HEADER.pack(MAGIC, len(banks), count, len(tracks),
                                     len(blocks.offsets) - 1, blocks.offsets[-1], BLOCK, len(voices), len(programs)))
            for key, (base, offset) in sorted(banks.items()):
                result.write(BANK.pack(*key, base, offset))
            result.write(slots)
            for key, address in sorted(tracks.items()):
                result.write(ENTRY.pack(key, address))
            for voice, ordinal in sorted(voices.items()):
                result.write(ENTRY.pack(voice, ordinal))
            for row in sorted(programs):
                result.write(PROGRAM.pack(*row))
            result.write(struct.pack(f"<{len(blocks.offsets)}I", *blocks.offsets))
            compressed.seek(0)
            while chunk := compressed.read(1024 * 1024):
                result.write(chunk)
            result.close()
            Path(result.name).replace(output)
    print(f"{len(banks)} banks, {len(voices)} voices, {len(programs)} program entries, "
          f"{len(tracks)} track keys, {sum(counts.values())} recordings, "
          f"{output.stat().st_size:,} bytes")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--resources", type=Path, required=True)
    parser.add_argument("--audio", type=Path, required=True)
    parser.add_argument("--output", type=Path, default=Path("dist/ViceSubNative/catalog.vsc"))
    args = parser.parse_args()
    build(local_archives(args.resources), args.audio, args.output)
