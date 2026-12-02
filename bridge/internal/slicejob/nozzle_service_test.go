package slicejob

import "testing"

func TestServiceRequestsMountedNozzleVolumeTypes(t *testing.T) {
	state := nozzleState(map[string]any{"id": 0.0, "type": "HH01"}, map[string]any{"id": 1.0, "type": "HH00"})
	r := newRig(t, func(o *Options) { o.PrinterState = func() map[string]any { return state } })
	r.slicer.sliced.volume = "High Flow,High Flow"
	sn := r.run(startReq())
	if sn.State != StateDone {
		t.Fatalf("%+v %v", sn, sn.Error)
	}
	r.slicer.mu.Lock()
	got := r.slicer.reqs[0].NozzleVolumeTypes
	r.slicer.mu.Unlock()
	if len(got) != 2 || got[0] != "High Flow" || got[1] != "High Flow" {
		t.Errorf("request: %v", got)
	}
}

func TestServiceRefusesSliceOutputWithOtherFlowType(t *testing.T) {
	state := nozzleState(map[string]any{"id": 0.0, "type": "HH01"}, map[string]any{"id": 1.0, "type": "HH00"})
	r := newRig(t, func(o *Options) { o.PrinterState = func() map[string]any { return state } })
	r.slicer.sliced.volume = "Standard,Standard"
	if sn := r.run(startReq()); sn.State != StateFailed {
		t.Fatalf("accepted: %+v", sn)
	}
}

func TestServiceRefusesUnknownNozzle(t *testing.T) {
	state := nozzleState(map[string]any{"id": 0.0, "type": "HH01"}, map[string]any{"id": 1.0, "type": "ZZ99"})
	r := newRig(t, func(o *Options) { o.PrinterState = func() map[string]any { return state } })
	if _, err := r.svc.Start(startReq()); err == nil {
		t.Fatal("unknown nozzle accepted")
	}
}
