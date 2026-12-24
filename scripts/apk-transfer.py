"""Transfer a locally signed APK using the exact unsigned CI artifact as a base."""

import argparse
import hashlib
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile

BLOCK = 64 * 1024
LIMIT = 512 * 1024 * 1024


def pack(base: Path, signed: Path, blocks: Path) -> None:
    size = signed.stat().st_size
    if not 0 < size <= LIMIT:
        raise ValueError("Unexpected APK size")
    with base.open("rb") as src, signed.open("rb") as dst, ZipFile(
        blocks, "x", compression=ZIP_DEFLATED, compresslevel=1
    ) as patch:
        patch.writestr("size", str(size))
        for offset in range(0, size, BLOCK):
            chunk = dst.read(BLOCK)
            if src.read(BLOCK) != chunk:
                patch.writestr(str(offset), chunk)


def restore(base: Path, signed: Path, blocks: Path, expected: str) -> None:
    digest = hashlib.sha256()
    with base.open("rb") as src, ZipFile(blocks) as patch:
        if patch.getinfo("size").file_size > 12:
            raise ValueError("Invalid length")
        size = int(patch.read("size"))
        if not 0 < size <= LIMIT:
            raise ValueError("Unexpected APK size")
        names = set(patch.namelist())
        with signed.open("xb") as dst:
            for offset in range(0, size, BLOCK):
                length = min(size - offset, BLOCK)
                name = str(offset)
                chunk = src.read(BLOCK)
                if name in names:
                    if patch.getinfo(name).file_size != length:
                        raise ValueError("Invalid block length")
                    chunk = patch.read(name)
                if len(chunk) != length:
                    raise ValueError("Truncated base or update")
                digest.update(chunk)
                dst.write(chunk)
    if digest.hexdigest() != expected.lower():
        raise ValueError("Restored APK differs from the locally signed file")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("pack", "restore"))
    parser.add_argument("base", type=Path)
    parser.add_argument("signed", type=Path)
    parser.add_argument("blocks", type=Path)
    parser.add_argument("--sha256")
    args = parser.parse_args()
    if args.mode == "pack":
        pack(args.base, args.signed, args.blocks)
    elif args.sha256:
        restore(args.base, args.signed, args.blocks, args.sha256)
    else:
        parser.error("restore requires --sha256")
