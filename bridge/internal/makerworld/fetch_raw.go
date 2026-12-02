package makerworld

import (
	"context"
	"io"
	"strconv"
)

// FetchRaw streams the 3MF of a MakerWorld instance into w without judging its content: unlike an import it does
// not require a sliced plate, because the slicer wants the unsliced project. It follows the same rules as an
// import: stored token, host allow-list, token sent to the API host only, size cap, idle timeout. It returns
// the number of bytes written. progress may be nil.
func (s *Service) FetchRaw(ctx context.Context, instanceID int64, w io.Writer, max int64, progress func(int64)) (int64, error) {
	if instanceID <= 0 || instanceID > maxID {
		return 0, ErrInvalid
	}
	if s.tokens.Get() == "" {
		return 0, ErrNoToken
	}
	if progress == nil {
		progress = func(int64) {}
	}
	var fr fileResp
	if err := s.call(ctx, "design-service/instance/"+strconv.FormatInt(instanceID, 10)+"/f3mf", "type=download", &fr); err != nil {
		return 0, err
	}
	n, err := s.c.downloadTo(ctx, fr.URL, w, max, progress)
	if err != nil {
		return n, err
	}
	if n == 0 {
		return 0, ErrBadFile
	}
	return n, nil
}
