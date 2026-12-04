package printer

import "testing"

// Plain resume must not bypass the stop-only policy of a non-AMS print_error.
func TestPublicResumeRefusedWhileNonAMSPrintErrorActive(t *testing.T) {
	for _, code := range []float64{0x0300_8001, 0x0500_4001, 0x0502_C03D} {
		c, pub, _ := freshClient(t, h2dState("PAUSE", func(pr map[string]any) { pr["print_error"] = code }))
		mustReason(t, c.Send(Request{Action: ActionResume}), ReasonErrorRequiresStop)
		if len(pub.payloads) != 0 {
			t.Errorf("print_error %x: resume published", int(code))
		}
		if err := c.Send(Request{Action: ActionStop}); err != nil {
			t.Errorf("stop must stay available: %v", err)
		}
	}
	// pause is never blocked
	c, _, _ := freshClient(t, h2dState("RUNNING", func(pr map[string]any) { pr["print_error"] = float64(0x0300_8001) }))
	if err := c.Send(Request{Action: ActionPause}); err != nil {
		t.Errorf("pause: %v", err)
	}
}

func TestPublicResumeStillWorks(t *testing.T) {
	cases := map[string]map[string]any{
		"user pause":         h2dState("PAUSE", nil),
		"print_error 0":      h2dState("PAUSE", func(pr map[string]any) { pr["print_error"] = float64(0) }),
		"AMS print_error":    h2dState("PAUSE", func(pr map[string]any) { pr["print_error"] = float64(0x0700_8011) }),
		"camera print_error": h2dState("PAUSE", func(pr map[string]any) { pr["print_error"] = float64(0x0C00_800E) }),
	}
	for name, st := range cases {
		c, pub, _ := freshClient(t, st)
		if err := c.Send(Request{Action: ActionResume}); err != nil || len(pub.payloads) != 1 {
			t.Errorf("%s: err=%v published=%d", name, err, len(pub.payloads))
		}
	}
}
