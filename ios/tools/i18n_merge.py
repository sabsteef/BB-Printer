#!/usr/bin/env python3
"""Merge translation fragments (tools/i18n/<target>-<area>.json) into the String Catalogs.

Fragment: {"English key": "nl text"} or, for plurals,
{"%lld plates": {"en": {"one": "%lld plate", "other": "%lld plates"}, "nl": {"one": "...", "other": "..."}}}
Optional per key: {"nl": "...", "en": "..."} when the English text differs from the key,
and "comment". Targets by file prefix: app-*, widget-*, both-* (both catalogs).
Existing catalog entries (extractionState etc.) are kept; nl is overwritten from fragments.
"""
import json, sys, pathlib

root = pathlib.Path(__file__).resolve().parent
frag_dir = root / "i18n"
out = {"app": root.parent / "PrintBridge/Localizable.xcstrings",
       "widget": root.parent / "PrintBridgeWidgets/Localizable.xcstrings"}

def unit(v):
    return {"stringUnit": {"state": "translated", "value": v}}

def loc(v):
    if isinstance(v, dict):
        return {"variations": {"plural": {k: unit(s) for k, s in v.items()}}}
    return unit(v)

def load(path):
    if path.exists():
        return json.loads(path.read_text())
    return {"sourceLanguage": "en", "strings": {}, "version": "1.0"}

cats = {t: load(p) for t, p in out.items()}
seen = {t: {} for t in out}
errors = []
for f in sorted(frag_dir.glob("*.json")):
    target = f.name.split("-")[0]
    targets = ["app", "widget"] if target == "both" else [target]
    for key, val in json.loads(f.read_text()).items():
        if isinstance(val, str):
            val = {"nl": val}
        for t in targets:
            prev = seen[t].get(key)
            if prev is not None and prev != val:
                errors.append(f"conflict {t}: {key!r} in {f.name}: {prev} vs {val}")
            seen[t][key] = val
            entry = cats[t]["strings"].setdefault(key, {})
            if val.get("comment"):
                entry["comment"] = val["comment"]
            if val.get("manual"):
                entry["extractionState"] = "manual"  # looked up at runtime (LocalizedStringKey(var)), not extractable
            locs = {"nl": loc(val["nl"])}
            if "en" in val:
                locs["en"] = loc(val["en"])
            entry["localizations"] = locs
for t, cat in cats.items():
    cat["strings"] = dict(sorted(cat["strings"].items()))
    out[t].write_text(json.dumps(cat, ensure_ascii=False, indent=2, sort_keys=False) + "\n")
if errors:
    print("\n".join(errors)); sys.exit(1)
print({t: len(c["strings"]) for t, c in cats.items()})
