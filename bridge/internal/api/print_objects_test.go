package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lanbridge/internal/files"
	"lanbridge/internal/printer"
	"lanbridge/internal/threemf"
)

func objectsServer(t *testing.T, gcodeState string) (http.Handler, *fakePrints) {
	t.Helper()
	svc := newPrints()
	svc.meta.Plates = []threemf.Plate{
		{Index: 1, Sliced: true, Objects: []threemf.Object{{ID: 10, Name: "Cube"}}},
		{Index: 2, Sliced: true, Objects: []threemf.Object{{ID: 21, Name: "Gear"}, {ID: 22, Name: "Lid"}, {ID: 23, Name: "Peg"}}},
	}
	st := map[string]any{"print": map[string]any{
		"gcode_state": gcodeState, "subtask_name": "Parts", "gcode_file": "Metadata/plate_2.gcode",
		"s_obj": []any{float64(23)},
	}}
	svc.metaStorages = []files.Storage{files.StorageUSB}
	return printServer(t, svc, st), svc
}

func objReq(h http.Handler, method, path, body string, device bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+testToken)
	if device {
		r.Header.Set(deviceTokenHeader, testDevice)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPrintObjectsListsCurrentPlate(t *testing.T) {
	h, _ := objectsServer(t, "RUNNING")
	w := objReq(h, http.MethodGet, "/api/v1/print/objects", "", false)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got jobObjects
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Job != "Parts" || got.Plate != 2 || len(got.Objects) != 3 || got.Objects[0].Name != "Gear" || got.Objects[0].Skipped || !got.Objects[2].Skipped {
		t.Fatalf("%+v", got)
	}
}

func TestPrintObjectsNeedsRunningPrint(t *testing.T) {
	h, _ := objectsServer(t, "IDLE")
	if w := objReq(h, http.MethodGet, "/api/v1/print/objects", "", false); w.Code != http.StatusPreconditionFailed {
		t.Fatalf("%d", w.Code)
	}
	if w := objReq(h, http.MethodPost, "/api/v1/print/objects/skip", `{"ids":[21]}`, true); w.Code != http.StatusPreconditionFailed {
		t.Fatalf("%d", w.Code)
	}
}

func TestPrintObjectsFileNotFound(t *testing.T) {
	h, svc := objectsServer(t, "RUNNING")
	svc.metaErr = files.ErrNotFound
	if w := objReq(h, http.MethodGet, "/api/v1/print/objects", "", false); w.Code != http.StatusNotFound {
		t.Fatalf("%d", w.Code)
	}
}

func TestSkipObjectsSendsCumulativeList(t *testing.T) {
	h, svc := objectsServer(t, "RUNNING")
	w := objReq(h, http.MethodPost, "/api/v1/print/objects/skip", `{"ids":[22]}`, true)
	if w.Code != http.StatusAccepted || len(svc.sent) != 1 {
		t.Fatalf("%d %s sent=%d", w.Code, w.Body, len(svc.sent))
	}
	got := svc.sent[0]
	if got.Action != printer.ActionSkipObjects || string(got.Params) != `{"ids":[23,22]}` {
		t.Fatalf("%s %s", got.Action, got.Params)
	}
}

func TestSkipObjectsRejectsForeignIDs(t *testing.T) {
	h, svc := objectsServer(t, "RUNNING")
	for _, body := range []string{`{"ids":[10]}`, `{"ids":[]}`, `{}`, `{"ids":[21],"x":1}`, `{"ids":"21"}`} {
		if w := objReq(h, http.MethodPost, "/api/v1/print/objects/skip", body, true); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if len(svc.sent) != 0 {
		t.Fatalf("nothing may be sent: %v", svc.sent)
	}
}

func TestSkipObjectsNeedsDeviceLogin(t *testing.T) {
	h, svc := objectsServer(t, "RUNNING")
	if w := objReq(h, http.MethodPost, "/api/v1/print/objects/skip", `{"ids":[21]}`, false); w.Code != http.StatusForbidden || len(svc.sent) != 0 {
		t.Fatalf("%d", w.Code)
	}
}

func TestSkipObjectsMapsPrinterRefusal(t *testing.T) {
	h, svc := objectsServer(t, "RUNNING")
	svc.sendErr = printer.Precondition(printer.ReasonNotPrinting)
	if w := objReq(h, http.MethodPost, "/api/v1/print/objects/skip", `{"ids":[21]}`, true); w.Code != http.StatusPreconditionFailed {
		t.Fatalf("%d", w.Code)
	}
}

func reasonOfBody(t *testing.T, body []byte) string {
	t.Helper()
	var e errorBody
	_ = json.Unmarshal(body, &e)
	return e.Reason
}

func TestSkipObjectsRefusesSkippingEverything(t *testing.T) {
	h, svc := objectsServer(t, "RUNNING")
	// 23 is already skipped; 21 + 22 would leave nothing.
	w := objReq(h, http.MethodPost, "/api/v1/print/objects/skip", `{"ids":[21,22]}`, true)
	if w.Code != http.StatusPreconditionFailed || reasonOfBody(t, w.Body.Bytes()) != printer.ReasonWouldSkipAll || len(svc.sent) != 0 {
		t.Fatalf("%d %s sent=%d", w.Code, w.Body, len(svc.sent))
	}
	if w := objReq(h, http.MethodPost, "/api/v1/print/objects/skip", `{"ids":[21]}`, true); w.Code != http.StatusAccepted {
		t.Fatalf("one left must pass: %d", w.Code)
	}
}

func TestPrintObjectsRefusesAmbiguousJobFile(t *testing.T) {
	h, svc := objectsServer(t, "RUNNING")
	svc.metaStorages = nil // same name on USB and eMMC
	for _, call := range [][3]string{{http.MethodGet, "/api/v1/print/objects", ""}, {http.MethodPost, "/api/v1/print/objects/skip", `{"ids":[21]}`}} {
		w := objReq(h, call[0], call[1], call[2], true)
		if w.Code != http.StatusPreconditionFailed || reasonOfBody(t, w.Body.Bytes()) != printer.ReasonJobFileAmbiguous {
			t.Fatalf("%s: %d %s", call[1], w.Code, w.Body)
		}
	}
	if len(svc.sent) != 0 {
		t.Fatal("nothing may be sent")
	}
}

func TestPrintObjectsMatchesGcodeFileName(t *testing.T) {
	svc := newPrints()
	svc.meta.Plates = []threemf.Plate{{Index: 1, Sliced: true, Objects: []threemf.Object{{ID: 1, Name: "A"}, {ID: 2, Name: "B"}}}}
	svc.metaStorages = []files.Storage{files.StorageUSB}
	svc.metaNames = []string{"Real name.gcode.3mf"}
	st := map[string]any{"print": map[string]any{"gcode_state": "RUNNING", "subtask_name": "Other", "gcode_file": "Real name.gcode.3mf"}}
	h := printServer(t, svc, st)
	if w := objReq(h, http.MethodGet, "/api/v1/print/objects", "", false); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestDecodeStrictRejectsAmbiguousKeys(t *testing.T) {
	h, svc := objectsServer(t, "RUNNING")
	for _, body := range []string{`{"ids":[21],"ids":[22]}`, `{"ids":[21],"IDS":[22]}`} {
		if w := objReq(h, http.MethodPost, "/api/v1/print/objects/skip", body, true); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if len(svc.sent) != 0 {
		t.Fatal("nothing may be sent")
	}
}
