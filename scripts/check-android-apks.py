"""Check Flutter's standalone release APKs on the Android CI runner."""

import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
from zipfile import ZIP_DEFLATED, ZipFile

# ABI: (ELF class, e_machine)
ABIS = {"arm64-v8a": (2, 183), "armeabi-v7a": (1, 40), "x86_64": (2, 62)}


def check_apk(apk, abi, identity, aapt):
    info = subprocess.check_output([aapt, "dump", "badging", apk], text=True)
    if not info.startswith(identity) or "application-debuggable" in info:
        raise ValueError(f"{apk}: incorrect app identity, build or release mode")
    if "android.permission.REQUEST_INSTALL_PACKAGES" not in info:
        raise ValueError(f"{apk}: missing Android update permission")
    manifest = subprocess.check_output(
        [aapt, "dump", "xmltree", apk, "--file", "AndroidManifest.xml"], text=True
    )
    for required in ("dev.autoclash.autoclash.updates", "UpdateFileProvider", "android.support.FILE_PROVIDER_PATHS"):
        if required not in manifest:
            raise ValueError(f"{apk}: missing update provider metadata: {required}")
    with ZipFile(apk) as archive:
        libraries = [f for f in archive.infolist() if f.filename.startswith("lib/") and not f.is_dir()]
        if {f.filename.split("/")[1] for f in libraries} != {abi}:
            raise ValueError(f"{apk}: unexpected or missing ABI")
        for name in ("libapp.so", "libflutter.so", "libgojni.so"):
            entry = archive.getinfo(f"lib/{abi}/{name}")
            with archive.open(entry) as stream:
                header = stream.read(20)
            if header[:4] != b"\x7fELF" or (header[4], int.from_bytes(header[18:20], "little")) != ABIS[abi]:
                raise ValueError(f"{apk}: wrong architecture for {name}")
            if entry.compress_type != ZIP_DEFLATED:
                raise ValueError(f"{apk}: {name} must be compressed")
        if archive.testzip() is not None:
            raise ValueError(f"{apk}: corrupt ZIP member")


def main(name, output):
    match = re.fullmatch(r"AutoClash-(\d+\.\d+\.\d+)-([1-9]\d*)", name)
    if not match:
        raise ValueError("Expected AutoClash-VERSION-BUILD")
    version, build = match.groups()
    identity = f"package: name='dev.autoclash.autoclash' versionCode='{build}' versionName='{version}'"
    aapt = Path(os.environ["ANDROID_HOME"]) / "build-tools" / "36.0.0" / "aapt2"
    if not aapt.is_file():
        aapt = sorted(aapt.parents[1].glob("*/aapt2"))[-1]
    rows = ["### Android APKs", "", "| ABI | Download (MB) |", "| --- | ---: |"]
    for abi in ABIS:
        apk = output / f"app-{abi}-release.apk"
        check_apk(apk, abi, identity, aapt)
        candidate = Path(f"{name}-android-{abi}-unsigned.apk")
        shutil.copyfile(apk, candidate)
        with candidate.open("rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        Path(f"{candidate}.sha256").write_text(f"{digest}  {candidate}\n", encoding="ascii")
        rows.append(f"| {abi} | {candidate.stat().st_size / 1_000_000:.2f} |")
    print("\n".join(rows))
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as summary:
        print("\n".join(rows), file=summary)


if __name__ == "__main__":
    main(sys.argv[1], Path(sys.argv[2]))
