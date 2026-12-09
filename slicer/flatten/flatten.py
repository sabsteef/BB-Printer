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
Machines and processes come from allow.py (missing = build failure). Filaments are every
Bambu/Generic system preset made for the H2D nozzle (allow.py rules; PLA Basic must exist).
"""
import json
import os
import re
import shutil
import sys

from allow import FILAMENT_PREFIXES, FILAMENT_TEMP_CEILING, MACHINES, PROCESSES, REQUIRED_FILAMENT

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


# Plate type -> the filament preset key holding its bed temperature; 0 there means "not on this plate".
PLATE_TEMP_KEYS = {
    "cool_plate": "cool_plate_temp", "eng_plate": "eng_plate_temp", "hot_plate": "hot_plate_temp",
    "textured_plate": "textured_plate_temp", "supertack_plate": "supertack_plate_temp",
}


def beds(flat):
    return [bed for bed, key in PLATE_TEMP_KEYS.items() if (num(flat.get(key)) or 0) > 0]


def slug(base):
    """Stable id part: "Bambu PLA Basic" -> "pla-basic" (the ids before the automatic list), "Bambu PLA Silk+" ->
    "pla-silk-plus", "Generic PETG HF" -> "generic-petg-hf"."""
    name = base[len("Bambu "):] if base.startswith("Bambu ") else base
    return re.sub(r"[^a-z0-9]+", "-", name.lower().replace("+", " plus")).strip("-")


def filament_presets(index, machine, nozzle):
    """Base name -> preset name for every instantiable Bambu/Generic filament made for the machine. A name with
    this nozzle size wins over a shared "... @BBL H2D" one."""
    picked = {}
    for name, d in index.items():
        if d.get("instantiation") != "true" or not name.startswith(FILAMENT_PREFIXES) or " @BBL H2D" not in name:
            continue
        if " @BBL H2DP" in name or not fits(index, name, machine):
            continue
        sized = re.search(r" (\d\.\d) nozzle$", name)
        if sized and sized.group(1) != nozzle:
            continue
        base = name.split(" @", 1)[0]
        if base not in picked or (sized and not re.search(r" \d\.\d nozzle$", picked[base])):
            picked[base] = name
    return picked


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
        machine = next(m["name"] for m in MACHINES if m["nozzle"] == nozzle)
        got = []
        for base, name in sorted(filament_presets(idx["filament"], machine, nozzle).items()):
            fl = resolve(idx["filament"], name)
            temp_min = deg(fl.get("nozzle_temperature_range_low"))
            temp_max = deg(fl.get("nozzle_temperature_range_high"))
            ftype = first(fl.get("filament_type"))
            if not ftype or not temp_min or not temp_max or temp_max > FILAMENT_TEMP_CEILING:
                print(f"note: {name} left out (type {ftype}, {temp_min}-{temp_max} C)", file=sys.stderr)
                continue
            entry = f"f-h2d{nozzle_tag(nozzle)}-{slug(base)}"
            if any(r["id"] == entry for r in presets):
                raise SystemExit(f"duplicate preset id {entry} ({name})")
            row = emit(entry, "filament", name, {"nozzle": nozzle})
            if not row:
                continue
            row["filament_type"] = ftype
            row["filament_id"] = fl.get("filament_id")
            # Whole degrees: the manifest contract (sliceproto.Preset) uses ints.
            row["temp_min"], row["temp_max"] = temp_min, temp_max
            row["bed_types_ok"] = beds(fl)
            if ftype.upper().startswith(("TPU", "TPE", "PEBA")):
                row["external_only"] = True
            got.append(base)
        if REQUIRED_FILAMENT not in got:
            raise SystemExit(f"{REQUIRED_FILAMENT} missing for nozzle {nozzle}")
        print(f"{len(got)} filaments for nozzle {nozzle}", file=sys.stderr)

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
