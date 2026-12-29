import argparse
from hashlib import file_digest, sha256
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

from . import build, catalog


INDEX = "ViceSubNative/catalog.vsc"
CATALOG_INFO = "ViceSubNative/catalog.json"
PROGRAM_INFO = "ViceSubNative/program.json"
PROGRAM = (build.PLUGIN, build.SETTINGS, PROGRAM_INFO)
SUBTITLES = (INDEX, CATALOG_INFO)
NOTICES = ("LICENSE", "NOTICE.md", "third_party/vise/LICENSE")
METADATA = json.loads((build.ROOT / "catalog.json").read_text(encoding="utf-8"))
PROGRAM_TAG = f"native-v{build.VERSION}"
CATALOG_TAG = f"native-catalog-v{METADATA['version']}"
NAMES = {
    "Program": f"ViceSubNative-Program-{build.VERSION}.exe",
    "Subtitles": f"ViceSubNative-Subtitles-{METADATA['version']}.exe",
    "Full": f"ViceSubNative-Full-{build.VERSION}-{METADATA['version']}.exe",
}


def digest(path):
    with path.open("rb") as stream:
        return file_digest(stream, "sha256").hexdigest()


def validate_release(tag, index, program):
    if tag not in (None, PROGRAM_TAG, CATALOG_TAG):
        raise ValueError(f"Expected {PROGRAM_TAG} or {CATALOG_TAG}, got {tag!r}")
    if not re.fullmatch(r"\d{4}\.\d{1,2}\.\d{1,2}\.\d+", METADATA["version"], re.ASCII):
        raise ValueError("Expected catalog version YYYY.M.D.N")
    source = METADATA["release"]
    if source != CATALOG_TAG and not re.fullmatch(r"native-v[0-9]+\.[0-9]+\.[0-9]+", source):
        raise ValueError("Invalid catalog release tag")
    if tag and not index:
        raise ValueError("A tagged release requires the verified precompiled catalog")
    if tag == CATALOG_TAG and (not program or source != tag):
        raise ValueError("Catalog releases must reuse the published program and own the new catalog")
    if tag == PROGRAM_TAG and program:
        raise ValueError("Program releases must use the newly built plugin")


def compile_installer():
    compiler = Path(os.environ["SystemRoot"]) / "Microsoft.NET/Framework64/v4.0.30319/csc.exe"
    stub = build.BUILD / "Setup.exe"
    sources = sorted((build.ROOT / "installer").glob("*.cs"))
    subprocess.run([compiler, "/nologo", "/target:winexe", "/platform:x64", "/optimize+", "/warnaserror",
                    "/codepage:65001", "/r:System.IO.Compression.dll", "/r:System.Web.Extensions.dll",
                    f"/out:{stub}", *sources], cwd=build.ROOT, check=True)
    return stub


def read_component(path, names):
    with ZipFile(path) as archive:
        expected = set(NOTICES) | set(names)
        if set(archive.namelist()) != expected or len(archive.infolist()) != len(expected):
            raise ValueError(f"Unexpected files in {path.name}")
        if sum(item.file_size for item in archive.infolist()) > 512 * 1024 * 1024:
            raise ValueError(f"Unexpected component size in {path.name}")
        return {name: archive.read(name) for name in names}


def program_files(source=None):
    files = read_component(source, PROGRAM) if source else {name: (build.DIST / name).read_bytes() for name in PROGRAM}
    expected = {"version": build.VERSION, "game": "1.0.2.1", "format": "VSNAT03",
                "sha256": sha256(files[build.PLUGIN]).hexdigest(), "settings": sha256(files[build.SETTINGS]).hexdigest()}
    if json.loads(files[PROGRAM_INFO]) != expected or not files[build.PLUGIN].startswith(b"MZ"):
        raise ValueError("Program version, format or checksum mismatch")
    return files


def subtitle_files(data, metadata):
    if (metadata["format"].encode("ascii") + b"\0" != catalog.MAGIC or metadata["game"] != "1.0.2.1" or
            len(data) < catalog.HEADER.size or sha256(data).hexdigest() != metadata["sha256"]):
        raise ValueError("Catalog version, format or checksum mismatch")
    magic, banks, slots, tracks, blocks, size, limit, voices, programs = catalog.HEADER.unpack_from(data)
    total = (catalog.HEADER.size + banks * catalog.BANK.size + (slots + tracks + voices) * catalog.ENTRY.size +
             programs * catalog.PROGRAM.size + 4 * (blocks + 1) + size)
    if (magic != catalog.MAGIC or not banks or not 0 < blocks <= 16384 or limit != catalog.BLOCK or total != len(data)):
        raise ValueError("Invalid catalog layout")
    return {INDEX: data, CATALOG_INFO: json.dumps(metadata, indent=2).encode("utf-8")}


def load_subtitles(path):
    if path.suffix.lower() == ".exe":
        files = read_component(path, SUBTITLES)
        if json.loads(files[CATALOG_INFO]) != METADATA:
            raise ValueError("Wrong published subtitle version")
        data = files[INDEX]
    else:
        data = path.read_bytes()
    return subtitle_files(data, METADATA)


def package(stub, folder, program, subtitles):
    packages = {}
    notices = {name: (build.ROOT / name).read_bytes() for name in NOTICES}
    for kind, payload in (("Program", program), ("Subtitles", subtitles), ("Full", program | subtitles)):
        path = folder / NAMES[kind]
        shutil.copyfile(stub, path)
        with ZipFile(path, "a") as archive:
            for name, data in (notices | payload).items():
                archive.writestr(ZipInfo(name), data, compress_type=ZIP_DEFLATED)
        packages[kind] = path
    return packages


def release(tag=None, index=None, program=None, output=None):
    from tests.smoke import smoke

    validate_release(tag, index, program)
    build.build(build.ROOT / "third_party/vise", True, None, None)
    stub = compile_installer()
    code = program_files(program)
    if index:
        subtitles = load_subtitles(index)
    else:
        fixture = (build.BUILD / "plugins" / INDEX).read_bytes()
        subtitles = subtitle_files(fixture, {**METADATA, "sha256": sha256(fixture).hexdigest()})
    output = output or build.DIST / "releases" / (f"{build.VERSION}-{METADATA['version']}" if index else "program")
    output.mkdir(exist_ok=True, parents=True)
    with tempfile.TemporaryDirectory(dir=output) as folder:
        packages = package(stub, Path(folder), code, subtitles)
        smoke(packages, code, subtitles)
        if not index:
            packages = {"Program": packages["Program"]}
        elif tag == CATALOG_TAG:
            del packages["Program"]
        elif tag and tag != METADATA["release"]:
            del packages["Subtitles"]
        if index:
            for name, data in ((build.PLUGIN, code[build.PLUGIN]), ("catalog.vsc", subtitles[INDEX])):
                path = Path(folder) / name
                path.write_bytes(data)
                packages[name] = path
        sums = Path(folder) / "SHA256SUMS.txt"
        sums.write_text("".join(f"{digest(path)}  {path.name}\n" for path in packages.values()),
                        encoding="ascii", newline="\n")
        for path in (*packages.values(), sums):
            print(path.replace(output / path.name))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Build offline Windows installers. Without --catalog only Program is exported.")
    parser.add_argument("--tag", help="Require a matching release tag and real catalog")
    parser.add_argument("--catalog", type=Path, help="Pinned catalog.vsc or a published Subtitles installer")
    parser.add_argument("--program", type=Path, help="Published Program installer for a subtitle-only release")
    parser.add_argument("--output", type=Path)
    options = parser.parse_args()
    release(options.tag, options.catalog, options.program, options.output)
