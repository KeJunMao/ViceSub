from contextlib import closing
from io import BytesIO
from pathlib import Path
import struct
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from tools.catalog import (BANK, BLOCK, ENTRY, HEADER, PROGRAM, Blocks, CENTRAL, HELI,
                           MUSIC, NPC, OFFICER, OFFICER_RADIO, PODCAST, RADIO, STEM, encode)


def fixture():
    Path("build/marks/plugins/ViceSubNative").mkdir(parents=True, exist_ok=True)
    output = Path("build/plugins/ViceSubNative/catalog.vsc")
    output.parent.mkdir(exist_ok=True, parents=True)
    output.with_name("settings.ini").write_bytes(b"[Subtitles]\r\nDiagnostics=0\r\n")
    raw = BytesIO()
    with closing(Blocks(raw)) as blocks:
        first = blocks.append(encode([(0, 2, "First line", "第一句"), (2, 4, "Second line", "第二句")], CENTRAL))
        second = blocks.append(encode([(0, 1.5, "Overhead", "空中支援")], HELI))
        third = blocks.append(encode([(0, 3, "Copy", "收到")], CENTRAL))
        fourth = blocks.append(encode([(0, 3, "Returning", "正在返航")], HELI))
        song = blocks.append(encode([(0, 2, "Before", "前一句"), (3, 6, "Music", "音乐"),
                                     (6, 9, "After", "后一句")], MUSIC))
        person = blocks.append(encode([(0, 1, "Hello", "你好")], NPC))
        reply = blocks.append(encode([(0, 1, "Hi there", "嗨")], NPC))
        officer = blocks.append(encode([(0, 1.5, "Wait", "等等")], OFFICER))
        call = blocks.append(encode([(0, 2, "Dispatch, come in", "呼叫调度中心")], OFFICER_RADIO))
        talk = blocks.append(encode([(0, 2, "Opening", "片头"), (345, 348, "Later", "后半段")], RADIO))
        podcast = blocks.append(encode([(0, 1, "First", "开场"), (30, 40, "Podcast", "播客")], RADIO))
        blocks.flush()
    with output.open("wb") as data:
        data.write(HEADER.pack(b"VSNAT03\0", 4, 9, 1, 1, len(raw.getvalue()), BLOCK, 1, 5))
        data.write(BANK.pack(1, 40, 9, 9, 9, 3, 4, 8, 16384))
        data.write(BANK.pack(2, 88, 1, 2, 2, 3, 4, 0, 4096))
        data.write(BANK.pack(2, 96, 3, 4, 4, 3, 4, 6, 12288))
        data.write(BANK.pack(4, 88, 0x0a8ac5ee, 0x1cf26ad1, 0x1ee1b464, 3, 4, 2, 8192))
        data.write(ENTRY.pack(1 | (CENTRAL << 29), first))
        data.write(ENTRY.pack(2 | (HELI << 29), second))
        data.write(ENTRY.pack(0x0a8ac5ee, person))
        data.write(ENTRY.pack(0x16c9de6a | (OFFICER << 29), officer))
        data.write(ENTRY.pack(0x1cf26ad1, reply))
        data.write(ENTRY.pack(0x1ee1b464 | (OFFICER_RADIO << 29), call))
        data.write(ENTRY.pack(3 | (CENTRAL << 29), third))
        data.write(ENTRY.pack(4 | (HELI << 29), fourth))
        data.write(ENTRY.pack(9, 0xffffffff))
        data.write(ENTRY.pack(123, song))
        data.write(ENTRY.pack(0x9a7458e0, 3))
        data.write(PROGRAM.pack(15, 0x55000000, 350203, 777, STEM, talk))
        data.write(PROGRAM.pack(15, 0x55000000, 350203, 779, STEM, talk))
        data.write(PROGRAM.pack(16, 0x55000000, 612350, 0, PODCAST, podcast))
        data.write(PROGRAM.pack(17, 0x55000000, 26000, 777, STEM, talk))
        data.write(PROGRAM.pack(18, 0x55000000, 26001, 777, STEM, podcast))
        data.write(struct.pack("<II", *blocks.offsets))
        data.write(raw.getvalue())
    Path("build/invalid.vsc").write_bytes(output.read_bytes()[:-1])
    for name, value in (("on", "true"), ("off", "false"), ("invalid", "falsey"), ("missing", "null")):
        root = Path("build") / name / "data/7952987A/saves/user/game/SettingsProfileSettings~test"
        for version in (1, 12):
            folder = root / f"v{version}"
            folder.mkdir(parents=True, exist_ok=True)
            setting = "false" if version == 1 else value
            document = ('{"$0xf8175bd0": ' + setting + '}').encode()
            (folder / "0").write_bytes(struct.pack("<4s7I", b"ASAV", 2, 2, 1, 0, 32, 0, len(document) + 32) + document)


if __name__ == "__main__":
    fixture()
