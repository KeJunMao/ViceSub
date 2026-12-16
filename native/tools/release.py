import argparse
from pathlib import Path, PurePosixPath
import shutil
import subprocess
import sys
import tempfile
from urllib.request import urlopen
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

from . import build, install, setup


PYTHON_VERSION = "3.14.11"
RUNTIME = f"python-{PYTHON_VERSION}-embed-amd64.zip"
RUNTIME_SHA256 = "52b9775fe08eb7344068fb2ea161482cd78fdccbbe921603271cd60aaaec5964"
NAME = f"ViceSubNative-{build.VERSION}-windows-x64"
FILES = {
    "Install.cmd": "tools/Install.cmd",
    "LICENSE": "LICENSE",
    "NOTICE.md": "NOTICE.md",
    "third_party/vise/LICENSE": "third_party/vise/LICENSE",
    "docs/install.md": "docs/install.md",
    "docs/usage.md": "docs/usage.md",
    "docs/editor.png": "docs/editor.png",
    "docs/layout.png": "docs/layout.png",
    "runtime/tools/catalog.py": "tools/catalog.py",
    "runtime/tools/install.py": "tools/install.py",
    "runtime/tools/resources.py": "tools/resources.py",
    "runtime/tools/setup.py": "tools/setup.py",
    "runtime/dist/package.json": "dist/package.json",
    **{f"runtime/dist/{name}": f"dist/{name}" for name in (install.PLUGIN, install.SETTINGS)},
}


def runtime():
    path = build.BUILD / RUNTIME
    if path.is_file() and install.digest(path) == RUNTIME_SHA256:
        return path
    url = f"https://www.python.org/ftp/python/{PYTHON_VERSION}/{RUNTIME}"
    with tempfile.TemporaryDirectory(dir=build.BUILD) as folder:
        incoming = Path(folder) / RUNTIME
        with urlopen(url, timeout=90) as response, incoming.open("wb") as output:
            shutil.copyfileobj(response, output)
        if install.digest(incoming) != RUNTIME_SHA256:
            raise ValueError("Embedded Python checksum mismatch")
        return incoming.replace(path)


def write_archive(output):
    if setup.verify_package(build.DIST) != build.VERSION:
        raise ValueError("Unexpected plugin version")
    with ZipFile(runtime()) as python, ZipFile(output, "w") as archive:
        for name, source in FILES.items():
            data = (build.ROOT / source).read_bytes()
            if name.endswith(".cmd"):
                data = data.replace(b"\r\n", b"\n").replace(b"\n", b"\r\n")
            archive.writestr(ZipInfo(f"{NAME}/{name}"), data, compress_type=ZIP_DEFLATED)
        for name in python.namelist():
            if PurePosixPath(name).name != name or "\\" in name:
                raise ValueError(f"Unexpected embedded Python path: {name}")
            archive.writestr(ZipInfo(f"{NAME}/runtime/{name}"), python.read(name), compress_type=ZIP_DEFLATED)


def release(tag):
    if tag is not None and tag != f"native-v{build.VERSION}":
        raise ValueError(f"Expected tag native-v{build.VERSION}, got {tag!r}")
    build.build(build.ROOT / "third_party/vise", True, None, None)
    releases = build.DIST / "releases"
    releases.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=releases) as folder:
        archive = Path(folder) / f"{NAME}.zip"
        write_archive(archive)
        subprocess.run([sys.executable, "-m", "tests.smoke", str(archive)], check=True, cwd=build.ROOT)
        checksum = archive.with_suffix(".zip.sha256")
        checksum.write_text(f"{install.digest(archive)}  {archive.name}\n", encoding="ascii", newline="\n")
        for path in (archive, checksum):
            print(path.replace(releases / path.name))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Test and build the Windows release archive")
    parser.add_argument("--tag", help="Require a tag matching pyproject.toml")
    release(parser.parse_args().tag)
