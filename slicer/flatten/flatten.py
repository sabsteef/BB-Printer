#!/usr/bin/env python3
"""Build-stage only: turn the slicers' bundled system presets into /cfg.

usage: flatten.py BS_PROFILES_BBL ORCA_PROFILES_ROOT OUT_DIR

BS_PROFILES_BBL     <bs>/resources/profiles/BBL (plain json, inherits chains)
ORCA_PROFILES_ROOT  dir holding BBL.json + BBL/ (sparse checkout of resources/profiles)
OUT_DIR             writes bs/<id>.json (flattened), orca/system/{BBL.json,BBL/} (copied
                    untouched, Orca resolves inherits itself) and manifest.json

The CLI of Bambu Studio only takes flat files (no inherits). Rules learned in the spike
(notes/2026-11-30-slicer-spike.md Q2): merge the inherits chain, from=user, machine
keeps inherits=<own name> (else -17), *_settings_id set, filament id is a 1-item list.
Only presets in allow.py are emitted. Missing machine/process = build failure, a missing
filament is skipped with a warning (PLA Basic must exist per nozzle).
"""
import json
import os
import re
import shutil
import sys

from allow import FILAMENTS, MACHINES, PROCESSES

FILES = {}  # (dir, preset name) -> file path relative to dir
SETTINGS_ID = {"machine": "printer_settings_id", "process": "print_settings_id", "filament": "filament_settings_id"}


def load_dir(root):
    """name -> parsed json for every preset file below root (file paths in FILES)."""
    index = {}
    for dp, _, fs in os.walk(root):
        for f in fs:
            if not f.endswith(".json"):
                continue
            try:
                with open(os.path.join(dp, f), encoding="utf-8") as fh:
                    d = json.load(fh)
            except (OSError, ValueError):
                continue
            if isinstance(d, dict) and "name" in d:
                index[d["name"]] = d
                FILES[(root, d["name"])] = os.path.relpath(os.path.join(dp, f), root)
    return index


def resolve(index, name, seen=()):
    if name in seen:
        raise SystemExit(f"inherits cycle at {name}")
    d = index[name]
    base = resolve(index, d["inherits"], seen + (name,)) if d.get("inherits") else {}
    return {**base, **d}


def flatten(index, kind, name, models):
    r = resolve(index, name)
    r.pop("inherits", None)
    r.pop("instantiation", None)
    if kind == "machine":
        r["inherits"] = name  # REQUIRED, else -17 "process not compatible"
        model = models.get(r.get("printer_model"))
        if model:
            r["printer_model_id"] = model.get("model_id", "")
    r["from"] = "user"
    r[SETTINGS_ID[kind]] = [name] if kind == "filament" else name
    return r


def first(v):
    return v[0] if isinstance(v, list) and v else v


def num(v):
    try:
        return float(first(v))
    except (TypeError, ValueError):
        return None


def deg(v):
    n = num(v)
    return None if n is None else int(round(n))


def nozzle_tag(nozzle):
    return nozzle.replace(".", "")


def fits(index, name, machine):
    """Whether a filament preset may be used on the machine. A name without a nozzle size ("... @BBL H2D") is
    shared by several nozzles; it fits only when its compatible_printers lists the machine (or lists none)."""
    if re.search(r" \d\.\d nozzle$", name):
        return True
    key = find_ci(index, name)
    if not key:
        return True  # emit() reports the missing preset
    printers = resolve(index, key).get("compatible_printers") or []
    return not printers or machine in printers


def find_ci(index, name):
    low = name.lower()
    for k in index:
        if k.lower() == low:
            return k
    return None


def main(bs_root, orca_root, out):
    if os.path.exists(out):
        shutil.rmtree(out)
    os.makedirs(os.path.join(out, "bs"))

    idx = {k: load_dir(os.path.join(bs_root, k)) for k in ("machine", "process", "filament")}
    models = {d["name"]: d for d in idx["machine"].values() if d.get("type") == "machine_model"}

    orca_bbl = os.path.join(orca_root, "BBL")
    orca_idx = {k: load_dir(os.path.join(orca_bbl, k)) for k in ("machine", "process", "filament")}
    shutil.copytree(orca_bbl, os.path.join(out, "orca", "system", "BBL"))
    shutil.copy(os.path.join(orca_root, "BBL.json"), os.path.join(out, "orca", "system", "BBL.json"))

    presets = []

    def emit(entry, kind, name, extra):
        bs_name = find_ci(idx[kind], name)
        orca_name = find_ci(orca_idx[kind], name)
        engines, files = [], {}
        if bs_name:
            flat = flatten(idx[kind], kind, bs_name, models)
            rel = f"bs/{entry}.json"
            with open(os.path.join(out, rel), "w", encoding="utf-8") as fh:
                json.dump(flat, fh, indent=1, sort_keys=True)
            engines.append("bs")
            files["bs"] = rel
        if orca_name:
            engines.append("orca")
            files["orca"] = f"orca/system/BBL/{kind}/{FILES[(os.path.join(orca_bbl, kind), orca_name)]}"
        if not engines:
            return None
        row = {"id": entry, "kind": kind, "name": bs_name or orca_name, "engines": engines, "files": files}
        row.update(extra)
        row["_flat"] = flat if bs_name else resolve(orca_idx[kind], orca_name)
        presets.append(row)
        return row

    for m in MACHINES:
        row = emit(f"m-h2d{nozzle_tag(m['nozzle'])}", "machine", m["name"], {"nozzle": m["nozzle"], "printer_model": "Bambu Lab H2D"})
        if not row:
            raise SystemExit(f"machine preset missing: {m['name']}")
        if m.get("default"):
            row["default"] = True

    for p in PROCESSES:
        name = p["name"]
        mt = re.match(r"^(\d\.\d\d)mm (.+?) @BBL", name)
        row = emit(f"p-h2d{nozzle_tag(p['nozzle'])}-{mt.group(1).replace('.', '')}-{mt.group(2).lower().replace(' ', '-')}",
                   "process", name, {"nozzle": p["nozzle"], "quality": mt.group(2)})
        if not row:
            raise SystemExit(f"process preset missing: {name}")
        row["layer_height"] = num(row["_flat"].get("layer_height")) or float(mt.group(1))
        if p.get("default"):
            row["default"] = True

    for nozzle in sorted({m["nozzle"] for m in MACHINES}):
        # 0.8 presets carry the nozzle in the name; 0.4 ones either have none or " 0.4 nozzle"
        suffixes = [" @BBL H2D 0.8 nozzle", " @BBL H2D"] if nozzle == "0.8" else [" @BBL H2D", " @BBL H2D 0.4 nozzle"]
        machine = next(m["name"] for m in MACHINES if m["nozzle"] == nozzle)
        got = []
        for f in FILAMENTS:
            row = None
            for suffix in suffixes:
                if not fits(idx["filament"], f["base"] + suffix, machine):
                    continue
                row = emit(f"f-h2d{nozzle_tag(nozzle)}-{f['slug']}", "filament", f["base"] + suffix, {"nozzle": nozzle})
                if row:
                    break
            if not row:
                print(f"warning: no H2D {nozzle} preset for {f['base']}, skipped", file=sys.stderr)
                continue
            fl = row["_flat"]
            row["filament_type"] = first(fl.get("filament_type"))
            row["filament_id"] = fl.get("filament_id")
            # Whole degrees: the manifest contract (sliceproto.Preset) uses ints.
            row["temp_min"] = deg(fl.get("nozzle_temperature_range_low"))
            row["temp_max"] = deg(fl.get("nozzle_temperature_range_high"))
            if f.get("external_only"):
                row["external_only"] = True
            got.append(f["slug"])
        if "pla-basic" not in got:
            raise SystemExit(f"PLA Basic missing for nozzle {nozzle}")

    for row in presets:
        row.pop("_flat", None)
    presets.sort(key=lambda r: (r["kind"], r["id"]))
    with open(os.path.join(out, "manifest.json"), "w", encoding="utf-8") as fh:
        json.dump({"version": 1, "presets": presets}, fh, indent=1)
    print(f"{len(presets)} presets, {sum(1 for r in presets if 'bs' in r['engines'])} for bs, "
          f"{sum(1 for r in presets if 'orca' in r['engines'])} for orca")


if __name__ == "__main__":
    if len(sys.argv) != 4:
        raise SystemExit(__doc__)
    main(*sys.argv[1:])
