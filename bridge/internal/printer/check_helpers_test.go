package printer

import "testing"

// checkReq runs the registered Check of a request against a report, like Client.Send does.
func checkReq(state map[string]any, r Request) error {
	spec, ok := Lookup(r.Action)
	if !ok || spec.Check == nil {
		return nil
	}
	return spec.Check(state, r.Params)
}

func mustReason(t *testing.T, err error, want string) {
	t.Helper()
	if got := reasonOf(t, err); got != want {
		t.Fatalf("reason %q, want %q", got, want)
	}
}
