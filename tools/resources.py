from dataclasses import dataclass
from hashlib import sha256
import json
import os
from pathlib import Path
from urllib.request import Request, urlopen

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

    def matches(self, path):
        return path.is_file() and path.stat().st_size == self.size and digest(path) == self.checksum


PACKS = (
    Pack("Music", 50_673_095, "b8fa55e98699c6a19a0a9612b8650a69946d120b3231d70df1e56ea6a59be3d8"),
    Pack("NPC", 83_148_109, "59e95a3fbc1a602ab12f02780d0c74ffccabf9b3a3e5015f47881e62a3efc991"),
    Pack("Police", 2_003_592_198, "9b7c8893a8080e6ed0accdd86ebab10e4b767629dffe839b774e8fa066429721"),
    Pack("Radio", 36_241_317, "752cbc5989043e1823670ee5f25161eb730424a6d623ffcccd90371cb5705186"),
)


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
    if offset:
        headers["Range"] = f"bytes={offset}-"
    request = Request(f"{BASE_URL}/{pack.filename}", headers=headers)
    print(f"下载 {pack.filename}", flush=True)
    with urlopen(request, timeout=60) as response:
        if response.status == 200:
            offset = 0
        elif (response.status != 206 or
              response.headers.get("Content-Range") != f"bytes {offset}-{pack.size - 1}/{pack.size}"):
            raise OSError(f"下载范围异常，请重试 {pack.filename}")
        with partial.open("ab" if offset else "wb") as stream:
            while chunk := response.read(1024 * 1024):
                offset += len(chunk)
                if offset > pack.size:
                    raise ValueError(f"下载内容过长，已停止 {pack.filename}")
                stream.write(chunk)
                print(f"\r{pack.kind}  {offset / pack.size:6.1%}", end="", flush=True)
    print()
    if offset < pack.size:
        raise OSError(f"下载中断，请重试 {pack.filename}")
    if not pack.matches(partial):
        partial.unlink()
        raise ValueError(f"SHA-256 校验失败，请重新下载 {pack.filename}")
    return partial.replace(destination)


def acquire(folder, approve):
    cache = cache_dir()
    folders = [cache] if folder is None else [folder, cache]
    archives = find_archives(folders)
    missing = [pack for pack in PACKS if pack.kind not in archives]
    if missing:
        for pack in missing:
            print(f"缺失或校验失败  {pack.filename}  {pack.size / 1_000_000:.1f} MB")
        if not approve():
            raise ValueError(f"未下载。请将缺失的原始 ZIP 放入 {cache} 或指定 --resources。")
        for pack in missing:
            archives[pack.kind] = download(pack, cache)
    return archives
