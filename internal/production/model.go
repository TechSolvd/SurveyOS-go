// Package production owns employee research and manual production QA records.
package production

type Summary struct {
	Records   []Record    `json:"records"`
	Readiness *string     `json:"readiness,omitempty"`
	Area      *AreaTotals `json:"area,omitempty"`
}

type Record struct {
	RecordType        string `json:"recordType"`
	ID                string `json:"id,omitempty"`
	Topic             string `json:"topic,omitempty"`
	Status            string `json:"status,omitempty"`
	Finding           string `json:"finding,omitempty"`
	Source            string `json:"source,omitempty"`
	CheckedByID       string `json:"checkedById,omitempty"`
	Kind              string `json:"kind,omitempty"`
	Jurisdiction      string `json:"jurisdiction,omitempty"`
	Book              string `json:"book,omitempty"`
	Page              string `json:"page,omitempty"`
	Instrument        string `json:"instrument,omitempty"`
	RecordedOn        string `json:"recordedOn,omitempty"`
	DocumentID        string `json:"documentId,omitempty"`
	DocumentVersionID string `json:"documentVersionId,omitempty"`
	OwnerName         string `json:"ownerName,omitempty"`
	ParcelReference   string `json:"parcelReference,omitempty"`
	Address           string `json:"address,omitempty"`
	Zoning            string `json:"zoning,omitempty"`
	Lot               string `json:"lot,omitempty"`
	Subdivision       string `json:"subdivision,omitempty"`
	AdjoinerID        string `json:"adjoinerId,omitempty"`
	RecordingID       string `json:"recordingId,omitempty"`
	PointNumber       string `json:"pointNumber,omitempty"`
	Marker            string `json:"marker,omitempty"`
	Northing          string `json:"northing,omitempty"`
	Easting           string `json:"easting,omitempty"`
	Elevation         string `json:"elevation,omitempty"`
	SystemName        string `json:"systemName,omitempty"`
	HorizontalDatum   string `json:"horizontalDatum,omitempty"`
	VerticalDatum     string `json:"verticalDatum,omitempty"`
	GeoidModel        string `json:"geoidModel,omitempty"`
	ScaleFactor       string `json:"scaleFactor,omitempty"`
	Units             string `json:"units,omitempty"`
	ObservedOn        string `json:"observedOn,omitempty"`
	IsPrimary         *bool  `json:"isPrimary,omitempty"`
	ControlID         string `json:"controlId,omitempty"`
	Position          int32  `json:"position,omitempty"`
	Body              string `json:"body,omitempty"`
	Code              string `json:"code,omitempty"`
	Symbol            string `json:"symbol,omitempty"`
	Label             string `json:"label,omitempty"`
	Watershed         string `json:"watershed,omitempty"`
	LotSqft           string `json:"lotSqft,omitempty"`
	AllowedSqft       string `json:"allowedSqft,omitempty"`
	AllowedPercent    string `json:"allowedPercent,omitempty"`
	Category          string `json:"category,omitempty"`
	Description       string `json:"description,omitempty"`
	AreaSqft          string `json:"areaSqft,omitempty"`
	Included          *bool  `json:"included,omitempty"`
	SurfaceID         string `json:"surfaceId,omitempty"`
}

type AreaTotals struct {
	LotSqft       string `json:"lotSqft"`
	Allowance     string `json:"allowance,omitempty"`
	UsedSqft      string `json:"usedSqft"`
	RemainingSqft string `json:"remainingSqft,omitempty"`
	UsagePercent  string `json:"usagePercent,omitempty"`
	LotPercent    string `json:"lotPercent"`
}
