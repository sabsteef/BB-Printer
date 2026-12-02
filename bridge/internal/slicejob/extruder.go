package slicejob

import (
	"bytes"
	"encoding/xml"
	"io"
	"strconv"
	"strings"
)

// Extruder numbering lives here and nowhere else.
//
// The slicers number extruders 1 (left) and 2 (right): spike 2 saw filament_maps "2 1" put PLA on the right
// nozzle. printjob, which builds the AMS mapping, numbers them 0 (right) and 1 (left). LIVE: both assumptions
// follow the spikes and the official app; confirm on the H2D before the first print.

// Slicer extruder numbers.
const (
	slicerLeft  = 1
	slicerRight = 2
)

// ToPrintExtruder converts a slicer extruder number to printjob's.
func ToPrintExtruder(slicerNo int) (int, bool) {
	switch slicerNo {
	case slicerLeft:
		return 1, true
	case slicerRight:
		return 0, true
	}
	return 0, false
}

// ParseFilamentMaps reads the filament_maps ("2 1": slicer extruder per filament) of the requested plate from
// slice_info.config. A plate element is identified by its "index" metadata (its position when it has none).
// Maps of other plates or outside any plate are ignored; a missing or malformed entry for the plate yields nil.
func ParseFilamentMaps(sliceInfo []byte, plate int) []int {
	dec := xml.NewDecoder(bytes.NewReader(sliceInfo))
	var (
		inPlate, bad bool
		ordinal      int
		index        int
		cur          []int
		found        []int
	)
	closePlate := func() {
		if inPlate && !bad && cur != nil && index == plate && found == nil {
			found = cur
		}
		inPlate, bad, cur = false, false, nil
	}
	for tokens := 0; tokens < 200_000; tokens++ {
		tok, err := dec.RawToken()
		if err != nil {
			if err != io.EOF {
				return nil
			}
			break
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == "plate" {
				closePlate()
			}
		case xml.StartElement:
			if t.Name.Local == "plate" {
				closePlate()
				inPlate = true
				ordinal++
				index = ordinal
				continue
			}
			if t.Name.Local != "metadata" || !inPlate {
				continue
			}
			var key, val string
			for _, a := range t.Attr {
				switch a.Name.Local {
				case "key":
					key = a.Value
				case "value":
					val = a.Value
				}
			}
			switch key {
			case "index":
				if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
					index = n
				}
			case "filament_maps":
				if cur != nil {
					continue
				}
				for _, f := range strings.FieldsFunc(val, func(r rune) bool { return r == ' ' || r == ',' }) {
					n, err := strconv.Atoi(f)
					if err != nil {
						bad = true
						break
					}
					cur = append(cur, n)
				}
			}
		}
	}
	closePlate()
	return found
}

// PrintExtruders converts the first n entries of a filament_maps list. A missing or unknown entry yields -1:
// never a guess.
func PrintExtruders(maps []int, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = -1
		if i < len(maps) {
			if e, ok := ToPrintExtruder(maps[i]); ok {
				out[i] = e
			}
		}
	}
	return out
}
