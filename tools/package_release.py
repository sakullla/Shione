"""Package one cross-compiled TideEcho binary with its deployment files."""

import argparse
from pathlib import Path
import tarfile
import zipfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("goos", choices=("linux", "darwin", "windows"))
    parser.add_argument("goarch", choices=("amd64", "arm64"))
    parser.add_argument("--output", type=Path, default=Path("dist"))
    args = parser.parse_args()

    root = Path(__file__).resolve().parents[1]
    name = f"tideecho-{args.goos}-{args.goarch}"
    executable = "tideecho.exe" if args.goos == "windows" else "tideecho"
    files = [
        (args.binary, executable),
        (root / "README.md", "README.md"),
        (root / "docs/usage.md", "docs/usage.md"),
    ]
    for pattern in ("docs/design/*.md", "deploy/*.example.yaml"):
        for path in sorted(root.glob(pattern)):
            files.append((path, path.relative_to(root).as_posix()))
    for path in ("internal/report/assets/NOTICE.txt", "internal/regionflags/LICENSE-flag-icons"):
        files.append((root / path, f"notices/{Path(path).name}"))

    args.output.mkdir(parents=True, exist_ok=True)
    if args.goos == "windows":
        with zipfile.ZipFile(args.output / f"{name}.zip", "w", zipfile.ZIP_DEFLATED) as archive:
            for source, dest in files:
                archive.write(source, f"{name}/{dest}")
    else:
        with tarfile.open(args.output / f"{name}.tar.gz", "w:gz", compresslevel=6) as archive:
            for source, dest in files:
                info = archive.gettarinfo(str(source), f"{name}/{dest}")
                info.mode = 0o755 if dest == executable else 0o644
                with source.open("rb") as stream:
                    archive.addfile(info, stream)


if __name__ == "__main__":
    main()
