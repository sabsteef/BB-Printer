package printjob

import (
	"encoding/json"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"lanbridge/internal/files"
	"lanbridge/internal/printer"
	"lanbridge/internal/threemf"
)

var gcodeEntry = regexp.MustCompile(`^Metadata/[A-Za-z0-9_.-]{1,64}\.gcode$`)

const maxSubtask = 64

// SubtaskName derives the job name from the file name: stem without .gcode.3mf or .3mf, printable runes only,
// at most 64 bytes. It is never taken from the client separately.
func SubtaskName(name string) string {
	stem := strings.TrimSuffix(strings.TrimSuffix(name, ".3mf"), ".gcode")
	var b strings.Builder
	for _, r := range stem {
		if !unicode.IsPrint(r) || r == '"' || r == '\\' {
			continue
		}
		if b.Len()+len(string(r)) > maxSubtask {
			break
		}
		b.WriteRune(r)
	}
	if s := strings.TrimSpace(b.String()); s != "" {
		return s
	}
	return "print"
}

// gcodeParam is the 3MF entry holding the plate's gcode; the entry the meta reports wins when it is a plain
// Metadata/*.gcode name, else the Bambu default plate_N.gcode.
func gcodeParam(p threemf.Plate) string {
	if gcodeEntry.MatchString(p.Gcode) {
		return p.Gcode
	}
	return "Metadata/plate_" + strconv.Itoa(p.Index) + ".gcode"
}

// chosenBed is the bed_type sent: the client's choice, else the sliced type, else "auto".
func chosenBed(req Request, plate threemf.Plate) string {
	switch {
	case req.BedType != "":
		return req.BedType
	case plate.BedType != "":
		return plate.BedType
	}
	return printer.BedTypeAuto
}

func buildParams(req Request, md5 string, plate threemf.Plate, ix Indices, as []assignment) printer.ProjectFileParams {
	o := req.Options
	bed, _ := triState(o.BedLeveling)
	flow, _ := triState(o.FlowCalibration)
	nozzle, _ := triState(o.NozzleOffsetCalibrate)
	st, dir, _ := req.Target()
	remote, _ := files.RemotePath(dir, req.Name)
	url := printer.PrintURLPrefix + strings.TrimPrefix(path.Clean(remote), "/")
	file, sum := "", ""
	if st == files.StorageEMMC {
		url = printer.PrintURLPrefixEMMC + req.Name
		file, sum = req.Name, strings.ToUpper(md5)
	}
	p := printer.ProjectFileParams{
		Param:       gcodeParam(plate),
		URL:         url,
		File:        file,
		MD5:         sum,
		SubtaskName: SubtaskName(req.Name),
		UseAMS:      ix.UseAMS,
		AMSMapping:  ix.AMSMapping,
		AMSMapping2: ix.AMSMapping2,
		Timelapse:   o.Timelapse,
		BedLeveling: bed != 0, AutoBedLevel: bed,
		FlowCali: flow != 0, ExtrudeCali: flow,
		VibrationCali: boolOr(o.VibrationCalibration, true),
		LayerInspect:  boolOr(o.FirstLayerInspection, true),
		NozzleOffset:  nozzle,
		BedType:       chosenBed(req, plate),
	}
	for _, a := range as {
		p.Expect = append(p.Expect, printer.TrayExpect{
			AMSID: a.tray.AMSID, SlotID: a.tray.SlotID,
			Family: printer.MaterialFamily(a.fil.Type), Loose: o.AllowMaterialMismatch, Extruder: a.fil.Extruder,
		})
	}
	return p
}

func boolOr(b *bool, def bool) bool {
	if b == nil {
		return def
	}
	return *b
}

// Build turns a validated plan into the printer request.
func Build(p Plan) (printer.Request, error) {
	raw, err := json.Marshal(p.Params)
	if err != nil {
		return printer.Request{}, err
	}
	return printer.Request{Action: printer.ActionProjectFile, Params: raw}, nil
}
