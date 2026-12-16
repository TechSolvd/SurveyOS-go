package production

import (
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestProductionValidation(t *testing.T) {
	control := Record{RecordType: "control", PointNumber: "001A", Northing: "-1.23456", Easting: "0", Units: "US survey feet", SystemName: "Grid", HorizontalDatum: "NAD83", Source: "Field book"}
	require.True(t, control.Valid())
	control.Elevation = "0"
	require.False(t, control.Valid())
	control.VerticalDatum = "NAVD88"
	require.True(t, control.Valid())
	control.ScaleFactor = "0.000"
	require.False(t, control.Valid())
	control.ScaleFactor = "1.000"
	require.True(t, control.Valid())
	for _, bad := range []string{"-1", "NaN", "Infinity", "01-2", "1e2", "100.000000000000000000001"} {
		require.False(t, Record{RecordType: "limits", LotSqft: "100", AllowedPercent: bad, Source: "Survey"}.Valid(), bad)
	}
	require.True(t, Record{RecordType: "limits", LotSqft: "100", AllowedPercent: "100.0000", Source: "Survey"}.Valid())
	require.False(t, Record{RecordType: "limits", LotSqft: "100", AllowedPercent: "0", AllowedSqft: "0", Source: "Survey"}.Valid())
	require.False(t, Record{RecordType: "research", Topic: "QA", Status: "complete", CheckedByID: uuid.NewString()}.Valid())
	require.False(t, Record{RecordType: "research", Topic: "QA", Status: "complete", Source: "record"}.Valid())
	ref := Record{RecordType: "recording", Kind: "plat", Jurisdiction: "Test", Book: "0001", Source: "registry"}
	require.False(t, ref.Valid())
	ref.Page = "001"
	require.True(t, ref.Valid())
	ref.DocumentID = uuid.NewString()
	require.False(t, ref.Valid())
	ref.DocumentVersionID = uuid.NewString()
	ref.RecordedOn = "2025-02-29"
	require.False(t, ref.Valid())
}
