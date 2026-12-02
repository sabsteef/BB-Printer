#!/usr/bin/env python3
"""Compare keys Xcode extracted from code (.stringsdata) with the catalogs: reports missing and stale keys.
Usage: i18n_check.py <Intermediates.noindex dir>"""
import json, sys, pathlib
inter = pathlib.Path(sys.argv[1])
here = pathlib.Path(__file__).resolve().parent.parent
for tgt, cat in (("PrintBridge", "PrintBridge"), ("PrintBridgeWidgets", "PrintBridgeWidgets")):
    used = {}
    for f in inter.glob(f"**/Debug-*/{tgt}.build/**/*.stringsdata"):
        d = json.loads(f.read_text())
        for table, items in d.get("tables", {}).items():
            for it in items:
                used.setdefault((table, it["key"]), f.name)
    have = set(json.loads((here / cat / "Localizable.xcstrings").read_text())["strings"])
    keys = {k for (t, k) in used if t == "Localizable"}
    print(tgt, "used", len(keys), "catalog", len(have))
    print(" missing:", sorted(keys - have))
    print(" stale:", sorted(have - keys))
