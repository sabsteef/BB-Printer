package camera

import (
	"bytes"
	"strings"
	"testing"
)

func TestRewriteRequestsUpgradesSchemeOnlyInRequestLines(t *testing.T) {
	frame := []byte{'$', 1, 0, 4, 'r', 't', 's', 'p'}
	in := "DESCRIBE rtsp://relay:8554/streaming/live/1 RTSP/1.0\r\nCSeq: 2\r\n" +
		"Authorization: Digest username=\"bblp\", uri=\"rtsp://relay:8554/streaming/live/1\"\r\n\r\n" +
		string(frame) +
		"SET_PARAMETER rtsp://relay:8554/streaming/live/1 RTSP/1.0\r\nCSeq: 3\r\nContent-Length: 13\r\n\r\nrtsp://keep\r\n" +
		"OPTIONS * RTSP/1.0\r\nCSeq: 4\r\n\r\n"

	var out bytes.Buffer
	if err := rewriteRequests(&out, strings.NewReader(in)); err != nil {
		t.Fatalf("rewrite: %v", err)
	}

	want := "DESCRIBE rtsps://relay:8554/streaming/live/1 RTSP/1.0\r\nCSeq: 2\r\n" +
		"Authorization: Digest username=\"bblp\", uri=\"rtsp://relay:8554/streaming/live/1\"\r\n\r\n" +
		string(frame) +
		"SET_PARAMETER rtsps://relay:8554/streaming/live/1 RTSP/1.0\r\nCSeq: 3\r\nContent-Length: 13\r\n\r\nrtsp://keep\r\n" +
		"OPTIONS * RTSP/1.0\r\nCSeq: 4\r\n\r\n"
	if out.String() != want {
		t.Fatalf("got:\n%q\nwant:\n%q", out.String(), want)
	}
}

func TestRewriteRequestsRejectsOversizedHeaders(t *testing.T) {
	in := "DESCRIBE rtsp://x/1 RTSP/1.0\r\nX: " + strings.Repeat("a", maxHeaderBytes) + "\r\n\r\n"
	if err := rewriteRequests(&bytes.Buffer{}, strings.NewReader(in)); err == nil {
		t.Fatal("oversized header block must be rejected")
	}
}

func TestRewriteRequestsRejectsBadContentLength(t *testing.T) {
	for _, cl := range []string{"-1", "abc", "99999999"} {
		in := "SET_PARAMETER rtsp://x/1 RTSP/1.0\r\nContent-Length: " + cl + "\r\n\r\n"
		if err := rewriteRequests(&bytes.Buffer{}, strings.NewReader(in)); err == nil {
			t.Errorf("Content-Length %q must be rejected", cl)
		}
	}
}
