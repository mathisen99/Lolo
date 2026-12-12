"""Build the Arch and Debian/Ubuntu release packages from a clean Git checkout."""

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]
PACKAGING = ROOT / "deploy/packages"
MODULES = ("services/irc-gateway", "services/ai-worker")


def install(source, dest):
    dest.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(source, dest)
    dest.chmod(0o644)


def stage_files(usr):
    docs = usr / "share/doc/lolo"
    install(ROOT / "docs/linux-packages.md", docs / "INSTALL.md")
    install(ROOT / "LICENSE", docs / "copyright")
    install(ROOT / "LICENSE", usr / "share/licenses/lolo/LICENSE")
    for component, module in (("gateway", MODULES[0]), ("worker", MODULES[1])):
        install(ROOT / module / ".env.example", usr / f"share/lolo/examples/{component}.env")
    install(ROOT / "services/ai-worker/python/requirements.txt", usr / "share/lolo/python/requirements.txt")

    # Optional helper. Keep Cargo build products out of the system package.
    for name in ("Cargo.toml", "Cargo.lock", "src/main.rs"):
        install(ROOT / "services/ai-worker/suno-downloader" / name, usr / "share/lolo/suno-downloader" / name)

    units = usr / "lib/systemd/user"
    for template in sorted((ROOT / "deploy/systemd").glob("*.service")):
        dest = units / template.name
        install(template, dest)
        text = dest.read_text().replace("%h/Projects/Lolo/bin/", "/usr/bin/")
        text = text.replace("%h/Projects/Lolo/.venv", "%h/.local/share/lolo/venv")
        dest.write_text(text.replace("WorkingDirectory=%h/Projects/Lolo\n", ""))
    for unit in PACKAGING.glob("*.service"):
        install(unit, units / unit.name)


def build_programs(usr, env):
    bins = usr / "bin"
    bins.mkdir(parents=True)
    notices = usr / "share/doc/lolo/licenses"
    goroot = subprocess.check_output(["go", "env", "GOROOT"], text=True).strip()
    go_license = Path(goroot) / "LICENSE"
    if not go_license.exists():
        go_license = Path("/usr/share/licenses/go/LICENSE")
    install(go_license, notices / "Go/LICENSE")
    for module in MODULES:
        work = ROOT / module
        subprocess.run(["go", "build", "-mod=readonly", "-buildvcs=true", "-trimpath",
                        "-ldflags=-s -w", "-o", str(bins) + "/", "./cmd/..."],
                       cwd=work, env=env, check=True)
        deps = subprocess.check_output([
            "go", "list", "-mod=readonly", "-deps", "-f",
            "{{with .Module}}{{.Path}} {{.Dir}}{{end}}", "./cmd/...",
        ], cwd=work, env=env, text=True)
        for row in sorted(set(deps.splitlines())):
            if not row or row.startswith("lolo.local/"):
                continue
            name, directory = row.split(" ", 1)
            texts = [p for p in Path(directory).iterdir() if p.is_file() and
                     re.match(r"^(license|licence|copying|notice|copyright|patents)([-.]|$)", p.name, re.I)]
            if not texts:
                raise RuntimeError(f"No license found for {name}")
            for text in texts:
                install(text, notices / name / text.name)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    if subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT):
        parser.error("build release packages from a clean checkout so source links identify the commit")
    version_file = ROOT / "services/ai-worker/internal/release/version.go"
    version = re.search(r'^const Version = "([0-9.]+)"$', version_file.read_text(), re.M)[1]
    epoch = subprocess.check_output(["git", "show", "-s", "--format=%ct", "HEAD"], cwd=ROOT, text=True).strip()
    packages = []
    for arch in ("amd64", "arm64"):
        env = dict(os.environ, GOOS="linux", GOARCH=arch, CGO_ENABLED="0", GOWORK="off",
                   GOAMD64="v1", GOARM64="v8.0", SOURCE_DATE_EPOCH=epoch,
                   LOLO_PACKAGE_ARCH=arch, LOLO_PACKAGE_VERSION=version)
        with tempfile.TemporaryDirectory() as workdir:
            stage = Path(workdir)
            usr = stage / "usr"
            stage_files(usr)
            build_programs(usr, env)
            config = json.loads((PACKAGING / "nfpm.json").read_text())
            config["mtime"] = datetime.fromtimestamp(int(epoch), timezone.utc).isoformat()
            config["contents"] = []
            for path in sorted(usr.rglob("*")):
                if path.is_file():
                    relative = path.relative_to(stage).as_posix()
                    mode = 0o755 if path.parent == usr / "bin" else 0o644
                    config["contents"].append({"src": relative, "dst": "/" + relative,
                                               "file_info": {"mode": mode}})
                    os.utime(path, (int(epoch), int(epoch)))
            (stage / "nfpm.json").write_text(json.dumps(config))
            names = {"deb": f"lolo_{version}-1_{arch}.deb"}
            if arch == "amd64":
                names["archlinux"] = f"lolo-{version}-1-x86_64.pkg.tar.zst"
            for fmt, name in names.items():
                target = output / name
                subprocess.run(["nfpm", "package", "--config", "nfpm.json",
                                "--packager", fmt, "--target", str(target)],
                               cwd=stage, env=env, check=True)
                packages.append(target)
    with (output / "SHA256SUMS").open("w") as sums:
        for path in sorted(packages):
            sums.write(f"{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n")


if __name__ == "__main__":
    main()
