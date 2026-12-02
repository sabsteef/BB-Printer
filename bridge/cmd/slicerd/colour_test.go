package main

import (
	"slices"
	"testing"
)

func TestBuildArgsFilamentColour(t *testing.T) {
	job := engineJob{Engine: Engine{Name: "orca"}, Input: "/j/in.3mf", Plate: 1, Machine: "m", Process: "p", Filaments: []string{"f"}, WorkDir: "/w", Colour: "#FFFFFF"}
	a := buildArgs(job)
	if i := slices.Index(a, "--filament-colour"); i < 0 || a[i+1] != "#FFFFFF" || a[len(a)-1] != "/j/in.3mf" {
		t.Errorf("orca: %q", a)
	}
	job.Colour = ""
	if slices.Contains(buildArgs(job), "--filament-colour") {
		t.Error("no colour must add no argument")
	}
	job.Colour, job.Engine.Name = "#FFFFFF", "bs"
	if slices.Contains(buildArgs(job), "--filament-colour") {
		t.Error("bs draws no preview: no colour argument")
	}
}

func TestColourReachesTheEngine(t *testing.T) {
	e := setup(t, withModes("ok", "ok"))
	req := req3mf("orca")
	req.FilamentColour = "#B9D9EB"
	e.job(t, id1, req, "3mf")
	if r := e.run(t, id1); !r.OK {
		t.Fatalf("%+v", r)
	}
	if got := string(readFile(t, e.argsFile+".orca")); !slices.Contains(splitNul(got), "#B9D9EB") {
		t.Errorf("args %q", got)
	}
}

func splitNul(s string) []string {
	var out []string
	for start, i := 0, 0; i < len(s); i++ {
		if s[i] == 0 {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}
