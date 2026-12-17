package httpapi

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestProductionRecordShapes(t *testing.T) {
	for _, raw := range []string{
		`{"recordType":"research","topic":"Deeds","status":"complete","isPrimary":false}`,
		`{"recordType":"legend","code":"A","code":"B","label":"Corner"}`,
		`{"recordType":"note","kind":"Plat","position":1,"body":null}`,
		`{"recordType":"control","pointNumber":"01","systemName":"Grid","northing":"13","easting":"26","units":"m","horizontalDatum":"Local","source":"Book","isPrimary":true}`,
		`{"recordType":"surface","areaSqft":"10","description":"Lane","category":"Paving"}`,
		`{"RecordType":"primary","controlId":"123"}`,
		`{"recordType":"unknown"}`,
	} {
		_, err := decodeCommand("project.production", []byte(`{"id":"test","input":{"record":`+raw+`}}`))
		require.Error(t, err, raw)
	}
}
