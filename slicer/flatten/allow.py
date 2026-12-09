"""Hard allow-list of presets the image exposes (docs: notes/architecture/2026-11-30-nas-slicer.md section 2).

The bridge intersects the manifest with its own allow-list (internal/slicejob/allow.go);
this one only decides what gets flattened into the image. Names are the bundled system preset
names, case-insensitive. Filament names get " @BBL H2D" (+ " 0.8 nozzle") appended per nozzle.
"""

MACHINES = [
    {"name": "Bambu Lab H2D 0.4 nozzle", "nozzle": "0.4", "default": True},
    {"name": "Bambu Lab H2D 0.8 nozzle", "nozzle": "0.8"},
]

PROCESSES = [
    {"name": "0.12mm Fine @BBL H2D", "nozzle": "0.4"},
    {"name": "0.16mm Balanced Quality @BBL H2D", "nozzle": "0.4"},
    {"name": "0.20mm Standard @BBL H2D", "nozzle": "0.4", "default": True},
    {"name": "0.20mm Balanced Strength @BBL H2D", "nozzle": "0.4"},
    {"name": "0.24mm Standard @BBL H2D", "nozzle": "0.4"},
    {"name": "0.24mm Balanced Quality @BBL H2D 0.8 nozzle", "nozzle": "0.8"},
    {"name": "0.32mm Balanced Strength @BBL H2D 0.8 nozzle", "nozzle": "0.8"},
    {"name": "0.40mm Standard @BBL H2D 0.8 nozzle", "nozzle": "0.8", "default": True},
]

FILAMENTS = [
    {"slug": "pla-basic", "base": "Bambu PLA Basic"},
    {"slug": "pla-matte", "base": "Bambu PLA Matte"},
    {"slug": "petg-basic", "base": "Bambu PETG Basic"},
    {"slug": "petg-hf", "base": "Bambu PETG HF"},
    {"slug": "petg-matte", "base": "Bambu PETG Matte"},
    {"slug": "abs", "base": "Bambu ABS"},
    {"slug": "asa", "base": "Bambu ASA"},
    {"slug": "tpu-95a-hf", "base": "Bambu TPU 95A HF", "external_only": True},
    {"slug": "support-for-pla", "base": "Bambu Support For PLA"},
    # Generic presets: what a spool without a chip reports (tray_info_idx GFL99, GFG99, GFG96). One H2D preset
    # covers every nozzle size; flatten.py uses it for 0.8 only when it lists the 0.8 machine.
    {"slug": "pla-generic", "base": "Generic PLA"},
    {"slug": "petg-generic", "base": "Generic PETG"},
    {"slug": "petg-hf-generic", "base": "Generic PETG HF"},
]
