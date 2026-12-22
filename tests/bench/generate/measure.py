#!/usr/bin/env python3
# Copyright 2026 PolitePixels Limited
# SPDX-License-Identifier: Apache-2.0
"""Measure a real Piko project's generator in a fresh source copy.

Run with Python 3.11 or newer on Linux under the exclusive benchmark lane. The project must
use the same cmd/generator and internal.NewGenerator convention as the Piko
test-site and Prick. The only added code samples Go allocation counters around
the real entry point. Compiler invocations are outside the measured interval.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


def run(args, cwd, env, **kw):
    return subprocess.run(args, cwd=cwd, env=env, check=True, text=True, **kw)


def copy_project(source, dest, extra_excludes):
    # Cold starts have no .piko store, dist embed, or generated native outputs.
    excluded = (".git", ".piko", ".out", "node_modules", "bin", "tmp",
                "dist/embed", "dist/agents", "dist/aot", "dist/embed_gen.go")
    run(["rsync", "-a", *("--exclude=" + p for p in excluded),
         *("--exclude=" + p for p in extra_excludes),
         str(source) + "/", str(dest) + "/"], dest, os.environ)


def source_digest(tree):
    """Identify the complete benchmark inputs before instrumentation or module rewrites."""
    digest = hashlib.sha256()
    for entry in sorted(tree.rglob("*")):
        if entry.is_symlink():
            contents = b"link:" + os.fsencode(os.readlink(entry))
        elif entry.is_file():
            with entry.open("rb") as file:
                contents = hashlib.file_digest(file, "sha256").digest()
        else:
            continue
        digest.update(os.fsencode(entry.relative_to(tree)) + b"\0" + contents + b"\0")
    return digest.hexdigest()


def pin_modules(source, dest, piko, env):
    module = json.loads(run(["go", "mod", "edit", "-json"], dest, env,
                            capture_output=True).stdout)
    for replacement in module.get("Replace") or []:
        old, new = replacement["Old"], replacement["New"]
        if new.get("Version"):
            continue
        name = old["Path"]
        if name == "piko.sh/piko" or name.startswith("piko.sh/piko/"):
            target = piko / name.removeprefix("piko.sh/piko").lstrip("/")
        else:
            target = (source / new["Path"]).resolve()
        if old.get("Version"):
            name += "@" + old["Version"]
        run(["go", "mod", "edit", "-replace", name + "=" + str(target)], dest, env)


def instrument(dest, api, env, program):
    main = dest / "cmd/generator/main.go"
    source = main.read_text()
    if 'internal.NewGenerator(aotgen.Option())' not in source:
        raise ValueError("expected cmd/generator to register aotgen.Option()")
    # Replay the same project with the public registration API of each revision.
    if api == "legacy":
        source = source.replace('"piko.sh/piko/aot/aotgen"', '"piko.sh/piko"')
        source = source.replace('aotgen.Option()', 'piko.WithNativeAOT(os.Getenv("PIKO_NATIVE_AOT") == "1")')
    elif api == "web":
        source = source.replace('"piko.sh/piko/aot/aotgen"', '').replace('aotgen.Option()', '')
    main.write_text(source.replace("func main() {", "func generate() {", 1))
    (main.parent / "bench_allocs.go").write_text("""package main
import ("encoding/json"; "os"; "runtime")
func main() {
    var start, end runtime.MemStats
    runtime.ReadMemStats(&start)
    generate()
    runtime.ReadMemStats(&end)
    f, err := os.Create(os.Getenv("PIKO_BENCH_COUNTERS"))
    if err != nil { panic(err) }
    defer f.Close()
    if err := json.NewEncoder(f).Encode(map[string]uint64{
        "alloc_bytes": end.TotalAlloc - start.TotalAlloc,
        "allocs": end.Mallocs - start.Mallocs,
    }); err != nil { panic(err) }
}
""")
    run(["go", "build", "-o", str(program), "./cmd/generator"], dest, env)


def measure(dest, native, run_name, env, program):
    counters = dest / "bench-allocs.json"
    timing = dest / "bench-time.txt"
    log = dest / "bench-generator.log"
    with log.open("w") as out:
        try:
            run(["/usr/bin/time", "-f", "%e %M", "-o", str(timing),
                 str(program), "all"], dest,
                {**env, "PIKO_NATIVE_AOT": "1" if native else "0",
                 "PIKO_BENCH_COUNTERS": str(counters)}, stdout=out, stderr=subprocess.STDOUT)
        except subprocess.CalledProcessError:
            print(log.read_text()[-8000:], file=sys.stderr)
            raise
    manifest = dest / "dist/aot/manifest.json"
    if native != manifest.is_file():
        raise RuntimeError(f"generate all wrote an unexpected native manifest state: {manifest.is_file()}")
    secs, rss = timing.read_text().split()
    return {"native": native, "run": run_name, "seconds": float(secs),
            "max_rss_kib": int(rss), **json.loads(counters.read_text())}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("piko", type=Path)
    parser.add_argument("project", type=Path)
    parser.add_argument("--samples", type=int, default=3)
    parser.add_argument("--exclude", action="append", default=[],
                        help="omit a project-relative path when replaying against an older API")
    args = parser.parse_args()
    piko, project = args.piko.resolve(), args.project.resolve()
    if (piko / "aot/aotgen/option.go").is_file():
        api = "producer"
    elif "func WithNativeAOT(" in (piko / "options.go").read_text():
        api = "legacy"
    else:
        api = "web"
    if args.samples < 1:
        parser.error("--samples must be positive")
    env = {**os.environ, "GOWORK": "off", "GOFLAGS": "-mod=mod -buildvcs=false",
           "LOG_LEVEL": "error", "GOMEMLIMIT": "4GiB"}
    rev = run(["git", "rev-parse", "--short", "HEAD"], piko, env, capture_output=True).stdout.strip()
    project_rev = run(["git", "rev-parse", "--short", "HEAD"], project, env, capture_output=True).stdout.strip()
    with tempfile.TemporaryDirectory(prefix="piko-generator-build-") as scratch:
        template = Path(scratch) / "source"
        template.mkdir()
        program = Path(scratch) / "generator"
        copy_project(project, template, args.exclude)
        source_sha256 = source_digest(template)
        pin_modules(project, template, piko, env)
        instrument(template, api, env, program)
        for native in (False, True) if api != "web" else (False,):
            for sample in range(1, args.samples + 1):
                with tempfile.TemporaryDirectory(prefix="piko-generation-") as work:
                    dest = Path(work)
                    shutil.copytree(template, dest, dirs_exist_ok=True, symlinks=True)
                    for run_name in ("cold", "warm"):
                        row = measure(dest, native, run_name, env, program)
                        print(json.dumps({"piko": rev, "project": project.name,
                                          "project_head": project_rev, "project_sha256": source_sha256,
                                          "api": api,
                                          "sample": sample, "excluded": args.exclude, **row}), flush=True)


if __name__ == "__main__":
    main()
