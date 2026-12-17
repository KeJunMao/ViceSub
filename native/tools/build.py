import argparse
from hashlib import file_digest
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import sysconfig
import tomllib


ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / "build"
DIST = ROOT / "dist"
VERSION = tomllib.loads((ROOT / "pyproject.toml").read_text(encoding="utf-8"))["project"]["version"]
PLUGIN = "ViceSubNative.asi"
SETTINGS = "ViceSubNative/settings.ini"


def compile_binary(sdk, files, output, *, shared=False, testing=False):
    command = [sys.executable, "-m", "ziglang", "cc", "-std=c17", "-Wall", "-Wextra", "-Werror",
               f'-DVSN_VERSION="{VERSION}"', "-I", str(sdk), "-I", "src"]
    # Avoid requiring CPU extensions such as AVX-512 from the build host.
    command += ["-mcpu=baseline"]
    command += ["-O0", "-UNDEBUG"] if testing else ["-O2", "-s"]
    if shared:
        command += ["-shared"]
    else:
        command += ["-municode"]
    command += [*map(str, files), "-lcabinet", "-lgdi32", "-luser32", "-o", str(output)]
    subprocess.run(command, cwd=ROOT, check=True)


def build(sdk, test, audio, log):
    if sysconfig.get_platform() != "win-amd64":
        raise RuntimeError("ViceSub Native requires Windows x64")
    if not re.fullmatch(r"(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)", VERSION, re.ASCII):
        raise ValueError("Expected an X.Y.Z version in pyproject.toml")
    if log and not audio:
        raise ValueError("--log requires --audio")
    if (log or audio) and not test:
        raise ValueError("--audio and --log require --test")
    if not (sdk / "vise.h").is_file():
        raise FileNotFoundError("Expected --sdk to point to VISE sdk/include")
    BUILD.mkdir(exist_ok=True)
    (DIST / "ViceSubNative").mkdir(parents=True, exist_ok=True)
    sources = sorted((ROOT / "src").glob("*.c"))
    compile_binary(sdk, sources, BUILD / "ViceSubNative.dll", shared=True)
    shutil.copyfile(BUILD / "ViceSubNative.dll", DIST / PLUGIN)
    shutil.copyfile(ROOT / "config/settings.ini", DIST / SETTINGS)
    manifest = {"version": VERSION, "game": "1.0.2.1", "format": "VSNAT03"}
    for key, name in (("sha256", PLUGIN), ("settings", SETTINGS)):
        with (DIST / name).open("rb") as stream:
            manifest[key] = file_digest(stream, "sha256").hexdigest()
    (DIST / "ViceSubNative/program.json").write_text(json.dumps(manifest, indent=2), encoding="utf-8", newline="\n")
    if test:
        subprocess.run([sys.executable, "-m", "unittest", "discover", "-s", "tests"], cwd=ROOT, check=True)
        subprocess.run([sys.executable, "tests/fixture.py"], cwd=ROOT, check=True)
        compile_binary(sdk, ["tests/bridge.c"], BUILD / "vise_core.dll", shared=True, testing=True)
        compile_binary(sdk, ["tests/check.c", "src/catalog.c", "src/playback.c", "src/hud.c", "src/signals.c",
                             "src/editor.c", "src/panel.c", "src/profile.c", "src/audio.c", "src/trace.c"],
                       BUILD / "check.exe", testing=True)
        command = [str(BUILD / "check.exe")]
        if audio:
            command.append(str(audio))
            if log:
                command.append(str(log))
        subprocess.run(command, cwd=ROOT, check=True)
    print(f"ViceSub Native {VERSION}  {DIST / PLUGIN}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--sdk", type=Path, default=ROOT / "third_party/vise")
    parser.add_argument("--test", action="store_true")
    parser.add_argument("--audio", type=Path)
    parser.add_argument("--log", type=Path)
    args = parser.parse_args()
    build(args.sdk.resolve(), args.test, args.audio, args.log)
