from dataclasses import dataclass
from hashlib import sha256
import json
import os
from pathlib import Path
from urllib.request import Request, urlopen
import winreg

from .install import CATALOG, RECEIPT, digest, target


VERSION = "2026.12.7"
BASE_URL = f"https://github.com/liusihang/Veyra-LocalizationPlus/releases/download/localizationplus-db-{VERSION}"
BUILDER = "VSNAT03-1"
LEGACY_INDEX = {
    "revision": "d7e97335dd6c74891682faa76e875c196293a4a25f21b47ed6c3d65ef4b4fadd",
    "sha256": "714f0e9ffd5e481d4c857da8d57aa3c59eb6028522b72d55f84fd6cf30c33183",
}


@dataclass(frozen=True)
class Pack:
    kind: str
    size: int
    checksum: str

    @property
    def filename(self):
        return f"LocalizationPlus-Database-{self.kind}-{VERSION}.zip"

    @property
    def label(self):
        return self.filename

    def matches(self, path):
        return matches(path, self.size, self.checksum)


@dataclass(frozen=True)
class Segment(Pack):
    archive: Pack
    start: int

    @property
    def filename(self):
        return f"{self.checksum}.zst"

    @property
    def label(self):
        return f"{self.archive.kind} · {self.kind}"


POLICE = Pack("Police", 2_003_592_198, "9b7c8893a8080e6ed0accdd86ebab10e4b767629dffe839b774e8fa066429721")
PACKS = (
    Pack("Music", 50_673_095, "b8fa55e98699c6a19a0a9612b8650a69946d120b3231d70df1e56ea6a59be3d8"),
    Pack("NPC", 83_148_109, "59e95a3fbc1a602ab12f02780d0c74ffccabf9b3a3e5015f47881e62a3efc991"),
    POLICE,
    Pack("Radio", 36_241_317, "752cbc5989043e1823670ee5f25161eb730424a6d623ffcccd90371cb5705186"),
)
POLICE_SEGMENTS = (
    Segment("subtitles.zh-Hans", 51_107_672, "ef52f0bfbc4264bdb51b69d8bc5ba4f8de47169b21d4c3f4e62555a7adc25a0f",
            POLICE, 615),
    Segment("tracks", 51_796_337, "2a747a4d6db81fdba5ecf3f8ae44454321d09e4149e66c3f5e31636a95709052",
            POLICE, 678_142_734),
    Segment("police-metadata", 90_195_952, "b312738c60d8ad7da5890e7218e173328dd1a39a1bc27948834f5e53d38008ae",
            POLICE, 1_913_392_582),
)
DESKTOP_FILES = {
    "Music": {
        "tracks": (2_981_888, "541389a7e3668d663bc90b78096a7336200746edc9cc52b3fe2f582a8023c914"),
        "subtitles.zh-Hans": (4_603_904, "1e30f226556a7dd6dd3d0ac8176a477990a19a62c75baa32665443e9940f645d"),
    },
    "NPC": {
        "fingerprints": (53_387_264, "63dab85da8508cedb814e37dd8d41fb3674ccf98c892029babd990162be46c39"),
        "subtitles.zh-Hans": (40_484_864, "65d04c255b896aebf59b540e56379f0ad4753deea8b1c3306b75389ed0919908"),
    },
    "Police": {
        "tracks": (450_650_112, "1b92ae3dcd1cbe57ba63eb1f77fa43149ec020f59319e97982ed61654ca5f2f1"),
        "subtitles.zh-Hans": (367_230_976, "10b1e5c0811a97a8e4c6145628fe7f0f919c84a5473c5345f16ab581b2c1f6be"),
    },
    "Radio": {
        "tracks": (7_536_640, "1795ba55e07d33c1c5ff5a3c70161523fab9adcbfece28708b2946510accd676"),
        "subtitles.zh-Hans": (6_737_920, "963222c0ad739ced252fe2b898c506049dde67872907176b03c0521dfa05fa5a"),
    },
}


def matches(path, size, checksum):
    try:
        return path.is_file() and path.stat().st_size == size and digest(path) == checksum
    except OSError:
        return False


def desktop_dirs():
    data = Path(os.environ["APPDATA"]) / "dev.nsgo.vicesub"
    paths = []
    try:
        storage = json.loads((data / "storage.json").read_text(encoding="utf-8"))
        settings = json.loads(storage["studio"])
        paths.extend(settings.get(key) for key in ("Directory", "DownloadDir"))
    except (OSError, ValueError, TypeError, KeyError, AttributeError):
        pass
    try:
        key = r"Software\Microsoft\Windows\CurrentVersion\Uninstall\dev.nsgo.vicesub"
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, key) as entry:
            paths.append(winreg.QueryValueEx(entry, "InstallLocation")[0])
    except OSError:
        pass
    for path in paths:
        if isinstance(path, str) and Path(path).is_absolute() and len(Path(path).drive) == 2:
            yield Path(path)
    yield Path(os.environ["LOCALAPPDATA"]) / "Programs/ViceSub"
    yield data


def desktop_files(kind, folders):
    files = {}
    prefix = "unified." if kind == "Police" else ""
    for name, expected in DESKTOP_FILES[kind].items():
        for folder in folders:
            path = folder / kind.lower() / f"{prefix}{name}.sqlite"
            if matches(path, *expected):
                files[name] = path
                print(f"复用桌面版 {path}")
                break
    return files


def revision():
    values = [BUILDER, *(pack.checksum for pack in PACKS)]
    return sha256(":".join(values).encode("ascii")).hexdigest()


def index_info(index):
    return {"revision": revision(), "sha256": digest(index)}


def can_reuse(plugins):
    index = target(plugins, CATALOG)
    if not index.is_file():
        return False
    info = index_info(index)
    if info == LEGACY_INDEX:
        return True
    receipt = target(plugins, RECEIPT)
    if not receipt.is_file():
        return False
    try:
        return json.loads(receipt.read_text(encoding="utf-8")) == info
    except ValueError:
        return False


def cache_dir():
    return Path(os.environ["LOCALAPPDATA"]) / "ViceSubNative/resources"


def find_archives(folders):
    found = {}
    for pack in PACKS:
        for folder in folders:
            current = folder / pack.filename
            candidates = [current, *sorted(folder.glob(f"*-{pack.kind}-*.zip"))]
            match = next((path for path in dict.fromkeys(candidates) if pack.matches(path)), None)
            if match:
                found[pack.kind] = match
                print(f"已校验 {match}")
                break
    return found


def download(pack, folder):
    folder.mkdir(parents=True, exist_ok=True)
    destination = target(folder, pack.filename)
    partial = target(folder, f"{pack.checksum}.part")
    offset = partial.stat().st_size if partial.is_file() else 0
    if offset >= pack.size:
        if pack.matches(partial):
            return partial.replace(destination)
        offset = 0
    headers = {"User-Agent": "ViceSubNative-Setup"}
    if isinstance(pack, Segment):
        archive = pack.archive
        start, end = pack.start + offset, pack.start + pack.size - 1
        headers["Range"] = f"bytes={start}-{end}"
    else:
        archive = pack
        start, end = offset, pack.size - 1
        if offset:
            headers["Range"] = f"bytes={offset}-"
    request = Request(f"{BASE_URL}/{archive.filename}", headers=headers)
    print(f"下载 {pack.label}", flush=True)
    with urlopen(request, timeout=60) as response:
        if response.status == 200 and not isinstance(pack, Segment):
            offset = 0
        elif (response.status != 206 or
              response.headers.get("Content-Range") != f"bytes {start}-{end}/{archive.size}"):
            raise OSError(f"服务器未返回指定范围，请重试或手动导入 {archive.filename}")
        with partial.open("ab" if offset else "wb") as stream:
            while chunk := response.read(1024 * 1024):
                offset += len(chunk)
                if offset > pack.size:
                    raise ValueError(f"下载内容过长，已停止 {pack.label}")
                stream.write(chunk)
                print(f"\r{pack.kind}  {offset / pack.size:6.1%}", end="", flush=True)
    print()
    if offset < pack.size:
        raise OSError(f"下载中断，请重试 {pack.label}")
    if not pack.matches(partial):
        partial.unlink()
        raise ValueError(f"SHA-256 校验失败，请重新下载 {pack.label}")
    return partial.replace(destination)


def acquire(folder, approve):
    cache = cache_dir()
    folders = [cache] if folder is None else [folder, cache]
    sources = find_archives(folders)
    if len(sources) == len(PACKS):
        return sources
    roots = ([folder] if folder else []) + list(desktop_dirs())
    directories = list(dict.fromkeys(path for root in roots for path in (root, root / "GameSub")))
    missing = []
    for pack in PACKS:
        if pack.kind in sources:
            continue
        files = desktop_files(pack.kind, directories)
        if pack == POLICE:
            sources[pack.kind] = files
            for part in POLICE_SEGMENTS:
                if part.kind in files:
                    continue
                cached = target(cache, part.filename)
                if part.matches(cached):
                    files[part.kind] = cached
                else:
                    missing.append(part)
        elif files.keys() == DESKTOP_FILES[pack.kind].keys():
            sources[pack.kind] = files
        else:
            missing.append(pack)
    if missing:
        for pack in missing:
            print(f"缺失或校验失败  {pack.label}  {pack.size / 1_000_000:.1f} MB")
        if not approve():
            raise ValueError(f"未下载。请将缺失的原始 ZIP 放入 {cache} 或指定 --resources。")
        for pack in missing:
            destination = sources[pack.archive.kind] if isinstance(pack, Segment) else sources
            destination[pack.kind] = download(pack, cache)
    return sources
