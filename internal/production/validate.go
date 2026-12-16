package production

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

var decimal = regexp.MustCompile(`^-?[0-9]+([.][0-9]+)?$`)

func number(s string) bool {
	// Keep both operands of the lot × percentage calculation within
	// PostgreSQL numeric's combined scale. Never round input measurements.
	_, fraction, _ := strings.Cut(s, ".")
	return len(fraction) <= 8190 && decimal.MatchString(s)
}

func positive(s string) bool {
	return number(s) && !strings.HasPrefix(s, "-") && strings.Trim(s, "0.") != ""
}

func percentage(s string) bool {
	if !number(s) || strings.HasPrefix(s, "-") {
		return false
	}
	whole, fraction, _ := strings.Cut(s, ".")
	whole = strings.TrimLeft(whole, "0")
	return len(whole) < 3 || whole == "100" && strings.Trim(fraction, "0") == ""
}

func validID(raw string) bool {
	id, err := uuid.Parse(raw)
	return err == nil && id != uuid.Nil && id.String() == raw
}

func validDate(raw string) bool {
	if raw == "" {
		return true
	}
	d, err := time.Parse(time.DateOnly, raw)
	return err == nil && d.Year() > 0
}

// Valid checks the domain constraints after the HTTP decoder checks the
// record-specific allowlist and rejects duplicate or null properties.
func (r Record) Valid() bool {
	if r.ID != "" || r.IsPrimary != nil {
		return false
	}
	for _, v := range []string{r.Topic, r.Finding, r.Source, r.Kind, r.Jurisdiction, r.Book, r.Page, r.Instrument, r.OwnerName, r.ParcelReference, r.Address, r.Zoning, r.Lot, r.Subdivision, r.PointNumber, r.Marker, r.SystemName, r.HorizontalDatum, r.VerticalDatum, r.GeoidModel, r.Units, r.Body, r.Code, r.Symbol, r.Label, r.Watershed, r.Category, r.Description} {
		if strings.TrimSpace(v) != v || strings.ContainsRune(v, 0) {
			return false
		}
	}
	switch r.RecordType {
	case "research":
		return r.Topic != "" && slices.Contains([]string{"not_started", "in_progress", "needs_review", "complete", "not_applicable"}, r.Status) &&
			(r.Status != "complete" || r.Source != "" && r.CheckedByID != "") &&
			(r.CheckedByID == "" || validID(r.CheckedByID))
	case "recording":
		return r.Kind != "" && r.Jurisdiction != "" && r.Source != "" && validDate(r.RecordedOn) &&
			(r.Book != "") == (r.Page != "") && (r.Book != "" || r.Instrument != "") &&
			(r.DocumentID == "" && r.DocumentVersionID == "" || validID(r.DocumentID) && validID(r.DocumentVersionID))
	case "adjoiner":
		return r.OwnerName != "" && r.Source != ""
	case "link":
		return validID(r.AdjoinerID) && validID(r.RecordingID)
	case "control":
		return r.PointNumber != "" && number(r.Northing) && number(r.Easting) && r.Units != "" && r.SystemName != "" && r.HorizontalDatum != "" && r.Source != "" && validDate(r.ObservedOn) &&
			(r.Elevation == "" || number(r.Elevation) && r.VerticalDatum != "") && (r.ScaleFactor == "" || positive(r.ScaleFactor))
	case "primary":
		return validID(r.ControlID)
	case "note":
		return r.Kind != "" && r.Position > 0 && r.Body != ""
	case "legend":
		return r.Code != "" && r.Label != ""
	case "limits":
		return r.Source != "" && positive(r.LotSqft) && (r.AllowedSqft == "" || r.AllowedPercent == "") &&
			(r.AllowedSqft == "" || number(r.AllowedSqft) && !strings.HasPrefix(r.AllowedSqft, "-")) &&
			(r.AllowedPercent == "" || percentage(r.AllowedPercent))
	case "surface":
		return r.Category != "" && r.Description != "" && r.Included != nil && number(r.AreaSqft) && !strings.HasPrefix(r.AreaSqft, "-")
	case "include":
		return validID(r.SurfaceID) && r.Included != nil
	}
	return false
}
