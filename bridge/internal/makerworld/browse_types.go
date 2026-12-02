package makerworld

import (
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Limits for what the bridge hands to the app.
const (
	MaxPageLimit   = 30
	MaxOffset      = 5000
	MaxQueryRunes  = 80
	maxDescRunes   = 4000
	maxImages      = 12
	maxProfiles    = 40
	maxFilaments   = 16
	maxCompat      = 24
	maxNameRunes   = 80
	maxPlatesShown = 64
)

// Card is one model in a grid.
type Card struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	CoverURL  string `json:"cover_url,omitempty"`
	Author    string `json:"author,omitempty"`
	Likes     int64  `json:"likes"`
	Downloads int64  `json:"downloads"`
	Prints    int64  `json:"prints"`
}

// Page is one page of cards. NextOffset is 0 when there is no more.
type Page struct {
	Items      []Card `json:"items"`
	Total      int64  `json:"total"`
	Offset     int    `json:"offset"`
	NextOffset int    `json:"next_offset"`
	// Source is the nav key the page really comes from (feeds only): For you falls back to "Trending".
	Source string `json:"source,omitempty"`
}

// Author is the model's creator.
type Author struct {
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

// Compat is one printer/nozzle combination a profile is sliced for.
type Compat struct {
	Printer string `json:"printer"`
	Model   string `json:"model,omitempty"` // devModelName, e.g. O1D
	Other   bool   `json:"other,omitempty"` // from otherCompatibility: the profile has to be re-sliced

	NozzleDiameter float64 `json:"nozzle_diameter"`
}

// Filament is one material a profile uses.
type Filament struct {
	Type  string  `json:"type"`
	Color string  `json:"color,omitempty"`
	Name  string  `json:"name,omitempty"`
	Grams float64 `json:"grams"`
}

// ProfileInfo is one printable variant with its print facts. H2DCompatible is set by MarkH2D, not here.
type ProfileInfo struct {
	InstanceID     int64      `json:"instance_id"`
	ProfileID      int64      `json:"profile_id"`
	Title          string     `json:"title"`
	CoverURL       string     `json:"cover_url,omitempty"`
	Plates         int        `json:"plates"`
	PrintSeconds   int        `json:"print_seconds"`
	WeightGrams    float64    `json:"weight_grams"`
	NeedsAMS       bool       `json:"needs_ams"`
	Filaments      []Filament `json:"filaments"`
	Compatibility  []Compat   `json:"compatibility"`
	H2DCompatible  bool       `json:"h2d_compatible"`
	NozzleMismatch bool       `json:"nozzle_mismatch"`
	// Status is set by MarkH2D: ready, nozzle_mismatch, reslice_needed or other_printer.
	Status string `json:"status"`
	// PrinterName and NozzleDiameter say what the profile was sliced for ("A1", 0.4).
	PrinterName    string  `json:"printer_name,omitempty"`
	NozzleDiameter float64 `json:"nozzle_diameter,omitempty"`
}

// Profile statuses against the connected printer.
const (
	StatusReady          = "ready"
	StatusNozzleMismatch = "nozzle_mismatch"
	StatusReslice        = "reslice_needed"
	StatusOtherPrinter   = "other_printer"
)

// h2dModelCode is MakerWorld's devModelName for the H2D.
const h2dModelCode = "O1D"

// Detail is a model page.
type Detail struct {
	ID            int64         `json:"id"`
	Title         string        `json:"title"`
	Author        Author        `json:"author"`
	Images        []string      `json:"images"`
	Description   string        `json:"description"`
	Likes         int64         `json:"likes"`
	Downloads     int64         `json:"downloads"`
	Prints        int64         `json:"prints"`
	Favorited     bool          `json:"favorited"`
	Profiles      []ProfileInfo `json:"profiles"`
	H2DCompatible bool          `json:"h2d_compatible"`
}

// flexNum decodes a number the service sends as number or string.
type flexNum float64

func (f *flexNum) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n != n || n > 1e15 || n < -1e15 {
		*f = 0
		return nil
	}
	*f = flexNum(n)
	return nil
}

type userDTO struct {
	UID    flexID `json:"uid"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}

type compatDTO struct {
	DevModelName   string  `json:"devModelName"`
	DevProductName string  `json:"devProductName"`
	NozzleDiameter flexNum `json:"nozzleDiameter"`
}

type instanceDTO struct {
	ID              flexID  `json:"id"`
	ProfileID       flexID  `json:"profileId"`
	Title           string  `json:"title"`
	TitleTranslated string  `json:"titleTranslated"`
	Cover           string  `json:"cover"`
	PlateCnt        flexNum `json:"plateCnt"`
	Prediction      flexNum `json:"prediction"`
	Weight          flexNum `json:"weight"`
	NeedAms         bool    `json:"needAms"`
	Pictures        []struct {
		URL string `json:"url"`
	} `json:"pictures"`
	Filaments []struct {
		Type       string  `json:"type"`
		Color      string  `json:"color"`
		Name       string  `json:"name"`
		UsedWeight flexNum `json:"usedWeight"`
		UsedG      flexNum `json:"usedG"`
	} `json:"instanceFilaments"`
	Compatibility      *compatDTO  `json:"compatibility"`
	OtherCompatibility []compatDTO `json:"otherCompatibility"`
	// LIVE shape (2026-11-30): the compatibility and plates live under extention.modelInfo.
	Extention struct {
		ModelInfo struct {
			Compatibility      *compatDTO  `json:"compatibility"`
			OtherCompatibility []compatDTO `json:"otherCompatibility"`
			Plates             []struct {
				Index flexNum `json:"index"`
			} `json:"plates"`
		} `json:"modelInfo"`
	} `json:"extention"`
}

type designDTO2 struct {
	ID                flexID        `json:"id"`
	Title             string        `json:"title"`
	TitleTranslated   string        `json:"titleTranslated"`
	Cover             string        `json:"cover"`
	CoverURL          string        `json:"coverUrl"` // design detail names it coverUrl; search hits use cover
	CoverLandscape    string        `json:"coverLandscape"`
	Summary           string        `json:"summary"`
	SummaryTranslated string        `json:"summaryTranslated"`
	LikeCount         flexNum       `json:"likeCount"`
	DownloadCount     flexNum       `json:"downloadCount"`
	PrintCount        flexNum       `json:"printCount"`
	HasLike           bool          `json:"hasLike"`
	Creator           *userDTO      `json:"designCreator"`
	Instances         []instanceDTO `json:"instances"`
}

type pagedDTO struct {
	Total flexNum      `json:"total"`
	Hits  []designDTO2 `json:"hits"`
}

var (
	tagRE     = regexp.MustCompile(`<[^>]*>`)
	lineRE    = regexp.MustCompile(`(?i)<\s*(br\s*/?|/li)\s*>`)
	blockRE   = regexp.MustCompile(`(?i)<\s*(/p|/div|/h[1-6])\s*>`)
	scriptRE  = regexp.MustCompile(`(?is)<\s*(script|style)\b.*?<\s*/\s*(script|style)\s*>`)
	blankRuns = regexp.MustCompile(`\n{3,}`)
)

// PlainText turns upstream rich text into safe plain text: tags removed, entities decoded, control and
// format characters dropped, length capped. Nothing here is ever rendered as HTML.
func PlainText(in string, maxRunes int) string {
	if len(in) > 64<<10 {
		in = in[:64<<10]
	}
	s := scriptRE.ReplaceAllString(in, "")
	s = lineRE.ReplaceAllString(s, "\n")
	s = blockRE.ReplaceAllString(s, "\n\n")
	s = tagRE.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r == '\n' || r == '\t' {
			if r == '\t' {
				r = ' '
			}
		} else if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n++; n > maxRunes {
			break
		}
		b.WriteRune(r)
	}
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	return strings.TrimSpace(blankRuns.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

func pick(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func clampInt64(f flexNum) int64 {
	if f < 0 {
		return 0
	}
	return int64(f)
}

// safeHex keeps a filament colour only when it looks like one (RRGGBB or RRGGBBAA, optional #).
var hexRE = regexp.MustCompile(`^#?[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?$`)

func (s *Service) card(d designDTO2) (Card, bool) {
	if d.ID <= 0 {
		return Card{}, false
	}
	c := Card{
		ID:        int64(d.ID),
		Title:     plainTitle(pick(d.TitleTranslated, d.Title)),
		CoverURL:  s.safeCDN(pick(d.Cover, d.CoverURL)),
		Likes:     clampInt64(d.LikeCount),
		Downloads: clampInt64(d.DownloadCount),
		Prints:    clampInt64(d.PrintCount),
	}
	if d.Creator != nil {
		c.Author = cleanName(d.Creator.Name)
	}
	return c, true
}

// plainTitle strips markup from a one-line text and caps it.
func plainTitle(t string) string {
	return cleanTitle(strings.ReplaceAll(PlainText(t, maxTitleRunes*2), "\n", " "))
}

func cleanName(t string) string {
	t = plainTitle(t)
	if r := []rune(t); len(r) > maxNameRunes {
		t = string(r[:maxNameRunes])
	}
	return t
}

func (s *Service) page(p pagedDTO, offset, limit int) Page {
	out := Page{Items: []Card{}, Total: clampInt64(p.Total), Offset: offset}
	for _, h := range p.Hits {
		if c, ok := s.card(h); ok {
			out.Items = append(out.Items, c)
		}
	}
	if len(p.Hits) >= limit && offset+limit <= MaxOffset && (out.Total == 0 || int64(offset+limit) < out.Total) {
		out.NextOffset = offset + limit
	}
	return out
}

func (s *Service) detail(d designDTO2) Detail {
	out := Detail{
		ID:          int64(d.ID),
		Title:       plainTitle(pick(d.TitleTranslated, d.Title)),
		Images:      []string{},
		Profiles:    []ProfileInfo{},
		Likes:       clampInt64(d.LikeCount),
		Downloads:   clampInt64(d.DownloadCount),
		Prints:      clampInt64(d.PrintCount),
		Favorited:   d.HasLike,
		Description: PlainText(pick(d.SummaryTranslated, d.Summary), maxDescRunes),
	}
	if d.Creator != nil {
		out.Author = Author{Name: cleanName(d.Creator.Name), AvatarURL: s.safeCDN(d.Creator.Avatar)}
	}
	seen := map[string]bool{}
	addImg := func(raw string) {
		if u := s.safeCDN(raw); u != "" && !seen[u] && len(out.Images) < maxImages {
			seen[u] = true
			out.Images = append(out.Images, u)
		}
	}
	addImg(pick(d.Cover, d.CoverURL))
	addImg(d.CoverLandscape)
	for _, in := range d.Instances {
		if in.ID <= 0 || len(out.Profiles) >= maxProfiles {
			continue
		}
		p := ProfileInfo{
			InstanceID:    int64(in.ID),
			ProfileID:     int64(in.ProfileID),
			Title:         plainTitle(pick(in.TitleTranslated, in.Title)),
			CoverURL:      s.safeCDN(in.Cover),
			Plates:        min(max(len(in.Extention.ModelInfo.Plates), int(clampInt64(in.PlateCnt))), maxPlatesShown),
			PrintSeconds:  int(min(clampInt64(in.Prediction), 365*24*3600)),
			WeightGrams:   float64(max(in.Weight, 0)),
			NeedsAMS:      in.NeedAms,
			Filaments:     []Filament{},
			Compatibility: []Compat{},
		}
		for _, f := range in.Filaments {
			if len(p.Filaments) >= maxFilaments {
				break
			}
			col := ""
			if hexRE.MatchString(f.Color) {
				col = strings.ToUpper(strings.TrimPrefix(f.Color, "#"))
			}
			p.Filaments = append(p.Filaments, Filament{Type: cleanName(f.Type), Color: col, Name: cleanName(f.Name), Grams: float64(max(f.UsedWeight, f.UsedG, 0))})
		}
		primary, others := in.Extention.ModelInfo.Compatibility, in.Extention.ModelInfo.OtherCompatibility
		if primary == nil {
			primary = in.Compatibility
		}
		if len(others) == 0 {
			others = in.OtherCompatibility
		}
		add := func(c compatDTO, other bool) {
			name := cleanName(pick(c.DevProductName, c.DevModelName))
			if name != "" && len(p.Compatibility) < maxCompat {
				p.Compatibility = append(p.Compatibility, Compat{Printer: name, Model: cleanName(c.DevModelName), Other: other,
					NozzleDiameter: float64(max(c.NozzleDiameter, 0))})
			}
		}
		if primary != nil {
			add(*primary, false)
		}
		for _, c := range others {
			add(c, true)
		}
		if len(p.Compatibility) > 0 {
			p.PrinterName, p.NozzleDiameter = p.Compatibility[0].Printer, p.Compatibility[0].NozzleDiameter
		}
		for _, pic := range in.Pictures {
			addImg(pic.URL)
		}
		addImg(in.Cover)
		out.Profiles = append(out.Profiles, p)
	}
	return out
}

// h2dRE matches the H2D itself, not the H2D Pro or H2S names that share the prefix.
var h2dRE = regexp.MustCompile(`(?i)\bh2d\b(?:\s*pro)?`)

func isH2D(name string) bool {
	m := h2dRE.FindString(name)
	return m != "" && !strings.Contains(strings.ToLower(m), "pro")
}

// isH2DCompat: the device code O1D, or an H2D (not Pro) name when the code is missing.
func isH2DCompat(c Compat) bool {
	return c.Model == h2dModelCode || isH2D(c.Model) || isH2D(c.Printer)
}

// MarkH2D returns d with each profile's Status set against the H2D. nozzles are the diameters currently mounted
// (empty when the printer state is unknown: then only the model decides). ready: sliced for the H2D with a mounted
// nozzle; nozzle_mismatch: H2D but another nozzle; reslice_needed: the H2D is only in otherCompatibility;
// other_printer: sliced for another printer.
func MarkH2D(d Detail, nozzles []float64) Detail {
	out := d
	out.Profiles = make([]ProfileInfo, len(d.Profiles))
	out.H2DCompatible = false
	for i, p := range d.Profiles {
		p.Status = StatusOtherPrinter
		var primary *Compat
		otherH2D := false
		for j, c := range p.Compatibility {
			switch {
			case !c.Other && primary == nil:
				primary = &p.Compatibility[j]
			case c.Other && isH2DCompat(c):
				otherH2D = true
			}
		}
		switch {
		case primary != nil && isH2DCompat(*primary):
			p.Status = StatusNozzleMismatch
			// Unknown nozzles never count as a match: printing the wrong nozzle size ruins the print.
			if hasNozzle(nozzles, primary.NozzleDiameter) {
				p.Status = StatusReady
			}
		case otherH2D:
			p.Status = StatusReslice
		}
		p.H2DCompatible = p.Status == StatusReady
		p.NozzleMismatch = p.Status == StatusNozzleMismatch
		out.H2DCompatible = out.H2DCompatible || p.H2DCompatible
		out.Profiles[i] = p
	}
	return out
}

func hasNozzle(nozzles []float64, d float64) bool {
	for _, n := range nozzles {
		if n-d < 0.005 && d-n < 0.005 {
			return true
		}
	}
	return false
}

// safeCDN passes on an image link only when it is https on an allowed image host.
func (s *Service) safeCDN(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || s.c.checkIn(u, s.c.imageHosts) != nil {
		return ""
	}
	return u.String()
}
