package api

import (
	"net/http"
	"regexp"

	"bbprinter/internal/hms"
)

var langPattern = regexp.MustCompile(`^[a-z]{2}(-[A-Za-z]{2})?$`)

type hmsResponse struct {
	Messages []hms.Message `json:"messages"`
}

// hmsMessages returns the printer's active problems with texts in the requested language.
func (s *server) hmsMessages(w http.ResponseWriter, r *http.Request) {
	lang := r.URL.Query().Get("lang")
	if !langPattern.MatchString(lang) {
		lang = "en"
	}
	p, configured := s.settings.Printer()
	model := hms.ModelOf(p.Serial)
	lookup := func(kind hms.Kind, ecode string) string {
		if s.opts.HMS == nil || !configured {
			return ""
		}
		return s.opts.HMS.Text(model, kind, lang, ecode)
	}
	messages := hms.Visible(s.state.Snapshot().State, lookup)
	if messages == nil {
		messages = []hms.Message{}
	}
	writeJSON(w, http.StatusOK, hmsResponse{Messages: messages})
}
