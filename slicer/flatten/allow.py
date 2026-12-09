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

# Filaments are chosen automatically: every instantiable system preset whose name starts with one of these
# prefixes and whose compatible_printers lists the H2D machine of that nozzle. A spool reports its filament id
# (tray_info_idx); a preset per id lets a slice use exactly that filament. The bridge re-checks each one against
# its own per-material temperature caps (internal/slicejob/allow.go).
FILAMENT_PREFIXES = ("Bambu ", "Generic ")
# Highest nozzle temperature a filament preset may need; hotter ones (PPS, PPA) are left out.
FILAMENT_TEMP_CEILING = 300
# Must exist for every nozzle, else the build fails.
REQUIRED_FILAMENT = "Bambu PLA Basic"
