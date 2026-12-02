"""Rebuild the embedded snapshot from explicitly reviewed file contents."""
import gzip
import hashlib
import json
from pathlib import Path

here = Path(__file__).resolve().parent
root = here.parents[4]
files = []
for row in (here / "public.sha256").read_text().splitlines():
    digest, name = row.split("  ", 1)
    path = root / name
    if (path.resolve() != path or not path.is_relative_to(root)
            or not name.startswith(("contracts/", "services/"))
            or not name.endswith(".go") or name.endswith("_test.go")):
        raise ValueError(f"Invalid public source path: {name}")
    raw = path.read_bytes()
    if hashlib.sha256(raw).hexdigest() != digest:
        raise ValueError(f"Review changed source before updating its digest: {name}")
    lines = raw.decode("utf-8").removesuffix("\n").split("\n")
    if max(map(len, lines)) > 4096:
        raise ValueError(f"Oversized source line: {name}")
    files.append({"Path": name, "Lines": lines})
if [f["Path"] for f in files] != sorted({f["Path"] for f in files}):
    raise ValueError("Public manifest must contain unique sorted paths")
with (here / "public.json.gz").open("wb") as out:
    with gzip.GzipFile(filename="", mode="wb", fileobj=out, mtime=0) as compressed:
        compressed.write(json.dumps(files, ensure_ascii=False, separators=(",", ":")).encode())
