package httpapi

import (
	"encoding/json"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
)

var productionShapes = map[string]shape{
	"research":  {"", "topic status", "source checkedById finding"},
	"recording": {"", "kind jurisdiction source", "book page instrument recordedOn documentId documentVersionId"},
	"adjoiner":  {"", "ownerName source", "parcelReference address zoning lot subdivision"},
	"link":      {"", "adjoinerId recordingId", ""},
	"control":   {"", "pointNumber northing easting units systemName horizontalDatum source", "marker elevation verticalDatum geoidModel scaleFactor observedOn"},
	"primary":   {"", "controlId", ""},
	"note":      {"", "kind position body", ""},
	"legend":    {"", "code label", "symbol"},
	"limits":    {"", "lotSqft source", "watershed allowedSqft allowedPercent"},
	"surface":   {"", "category description areaSqft included", ""},
	"include":   {"", "surfaceId included", ""},
}

func checkProductionRecord(raw []byte) error {
	var discriminator struct {
		RecordType string `json:"recordType"`
	}
	if json.Unmarshal(raw, &discriminator) != nil {
		return access.ErrInvalid
	}
	shape, ok := productionShapes[discriminator.RecordType]
	if !ok {
		return access.ErrInvalid
	}
	members, err := fields(raw, "recordType "+shape.required, shape.optional)
	if err != nil {
		return err
	}
	for _, value := range members {
		if string(value) == `""` {
			return access.ErrInvalid
		}
	}
	return nil
}
