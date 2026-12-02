package camera

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	maxHeaderBytes = 16 << 10
	maxBodyBytes   = 64 << 10
)

// rewriteRequests copies the client-to-printer RTSP stream, changing only the scheme in
// request lines from rtsp:// to rtsps://. The printer's RTSP server redirects (301) any
// request whose URL is not rtsps://, but go2rtc talks plain RTSP to the relay.
// Interleaved binary frames ($ + channel + 16-bit length) and bodies pass through unchanged.
func rewriteRequests(dst io.Writer, src io.Reader) error {
	br := bufio.NewReaderSize(src, maxHeaderBytes)
	for {
		first, err := br.Peek(1)
		if err != nil {
			return eofOK(err)
		}
		if first[0] == '$' {
			if err := copyFrame(dst, br); err != nil {
				return err
			}
			continue
		}
		if err := copyRequest(dst, br); err != nil {
			return err
		}
	}
}

func copyFrame(dst io.Writer, br *bufio.Reader) error {
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(br, hdr); err != nil {
		return eofOK(err)
	}
	size := int64(hdr[2])<<8 | int64(hdr[3])
	if _, err := dst.Write(hdr); err != nil {
		return err
	}
	_, err := io.CopyN(dst, br, size)
	return err
}

func copyRequest(dst io.Writer, br *bufio.Reader) error {
	var head bytes.Buffer
	contentLength := int64(0)
	for lineNo := 0; ; lineNo++ {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) || head.Len()+len(line) > maxHeaderBytes {
			return errors.New("rtsp header block too large")
		}
		if err != nil {
			return eofOK(err)
		}
		text := string(line)
		if lineNo == 0 {
			text = upgradeRequestLine(text)
		} else if name, value, ok := strings.Cut(strings.TrimSpace(text), ":"); ok && strings.EqualFold(name, "Content-Length") {
			n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil || n < 0 || n > maxBodyBytes {
				return fmt.Errorf("invalid rtsp Content-Length %q", strings.TrimSpace(value))
			}
			contentLength = n
		}
		head.WriteString(text)
		if strings.TrimSpace(text) == "" {
			break
		}
	}
	if _, err := dst.Write(head.Bytes()); err != nil {
		return err
	}
	_, err := io.CopyN(dst, br, contentLength)
	return err
}

func upgradeRequestLine(line string) string {
	method, rest, ok := strings.Cut(line, " ")
	if !ok {
		return line
	}
	if after, found := strings.CutPrefix(rest, "rtsp://"); found {
		return method + " rtsps://" + after
	}
	return line
}

func eofOK(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
