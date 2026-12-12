"""Assemble only the verified artifacts from this workflow run, before signing."""

import hashlib
from pathlib import Path
import shutil
import sys


def manifests(version):
    platforms = {"macos": [], "windows": [], "linux": []}
    desktop = f"CCX-Desktop-{version}"
    for arch in ("amd64", "arm64"):
        platforms["macos"] += [
            f"ccx-darwin-{arch}",
            f"{desktop}-darwin-{arch}.dmg",
            f"{desktop}-darwin-{arch}.zip",
        ]
        platforms["windows"] += [
            f"ccx-windows-{arch}.exe",
            f"{desktop}-windows-{arch}-setup.exe",
            f"{desktop}-windows-{arch}-store.msix",
        ]
        platforms["linux"] += [f"ccx-linux-{arch}", f"{desktop}-linux-{arch}.AppImage"]
    return platforms


def assemble(tag, stage, output):
    platforms = manifests(tag.removeprefix("v"))
    expected = {name for names in platforms.values() for name in names}
    expected |= {name + ".sha256" for name in expected}
    files = {}
    for path in stage.rglob("*"):
        if not path.is_file():
            continue
        if path.name in files or path.name not in expected or not path.stat().st_size:
            raise ValueError(f"Duplicate, unexpected or empty asset: {path}")
        files[path.name] = path
    if missing := expected - files.keys():
        raise ValueError(f"Missing release assets: {sorted(missing)}")

    output.mkdir()
    combined = []
    for platform, names in platforms.items():
        lines = []
        for name in names:
            with files[name].open("rb") as asset:
                digest = hashlib.file_digest(asset, "sha256").hexdigest()
            if files[name + ".sha256"].read_text().strip() != digest:
                raise ValueError(f"Checksum mismatch: {name}")
            lines.append(f"{digest}  {name}\n")
        (output / f"checksums-{platform}.txt").write_text("".join(lines))
        combined.extend(lines)
    (output / "checksums.txt").write_text("".join(combined))
    for name, path in files.items():
        shutil.copyfile(path, output / name)


if __name__ == "__main__":
    tag = Path("VERSION").read_text().strip()
    if sys.argv[1] != tag:
        sys.exit(f"Release tag {sys.argv[1]} does not match VERSION {tag}")
    assemble(tag, Path("release-stage"), Path("release-assets"))
