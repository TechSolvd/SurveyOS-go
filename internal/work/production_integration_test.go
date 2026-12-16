//go:build integration

package work_test

import (
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/production"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestProductionLinksAndPrimary(t *testing.T) {
	f := setupCommands(t)
	client := f.do("client.create", Result{}, "", Input{Name: "Synthetic", Kind: "person", BillingAddress: "Test"})
	create := func(proposal bool) Result {
		return f.do("project.create", Result{}, "", Input{Name: "Example", SiteAddress: "Test", Service: "QA", ClientID: client.ID, Proposal: proposal})
	}
	project, other, quote := create(false), create(false), create(true)
	command := func(p Result, r production.Record) Command {
		return workCommand(f.north, "project.production", p, "", Input{Record: &r})
	}
	apply := func(r production.Record) {
		t.Helper()
		c := command(project, r)
		project = f.run(f.manager, c, nil)
		require.Equal(t, project, f.run(f.manager, c, nil))
	}
	recording := production.Record{RecordType: "recording", Kind: "plat", Jurisdiction: "Test", Book: "0006", Page: "001", Source: "Registry"}
	f.run(f.manager, command(quote, recording), access.ErrConflict)
	f.run(f.outsider, command(project, recording), access.ErrForbidden)
	foreign := f.run(f.manager, command(other, recording), nil)
	foreignID := f.query("SELECT id::text FROM recording_references WHERE project_id=$1", foreign.ID)
	backend, doc, version := uuid.NewString(), uuid.NewString(), uuid.NewString()
	f.exec("INSERT INTO storage_backends(id,name,kind,bucket) VALUES($1,'Files','local','private')", backend)
	f.exec("INSERT INTO documents(id,office_id,project_id,category,title) VALUES($1,$2,$3,'operational','Plat')", doc, f.north, project.ID)
	f.exec(`INSERT INTO document_versions(id,document_id,number,filename,mime,backend_id,object_key,sha256,size,created_by)
        VALUES($1,$2,1,'plat.pdf','application/pdf',$3,'source',decode(repeat('00',32),'hex'),1,$4)`, version, doc, backend, f.coordinator)
	recording.DocumentID, recording.DocumentVersionID = doc, version
	f.run(f.manager, command(project, recording), access.ErrNotFound)
	f.exec("UPDATE document_versions SET state='ready',scanned_at=statement_timestamp(),integrity='verified'")
	f.run(f.manager, command(foreign, recording), access.ErrNotFound)
	apply(recording)
	_, err := f.store.Pool.Exec(f.ctx, "UPDATE document_versions SET retired_at=statement_timestamp() WHERE id=$1", version)
	require.ErrorContains(t, err, "recording_requires_ready")
	apply(production.Record{RecordType: "adjoiner", OwnerName: "Taylor", ParcelReference: "000123", Source: "Parcel map"})
	link := production.Record{RecordType: "link", RecordingID: foreignID, AdjoinerID: f.query("SELECT id::text FROM adjoiners")}
	f.run(f.manager, command(project, link), access.ErrNotFound)
	link.RecordingID = f.query("SELECT id::text FROM recording_references WHERE project_id=$1", project.ID)
	apply(link)
	control := production.Record{RecordType: "control", PointNumber: "0101", Northing: "-3.01", Easting: "4.56", SystemName: "Grid", HorizontalDatum: "Local", Source: "Book", Units: "feet"}
	for _, number := range []string{"0101", "0102"} {
		control.PointNumber = number
		apply(control)
		id := f.query("SELECT id::text FROM control_points WHERE point_number=$1", number)
		apply(production.Record{RecordType: "primary", ControlID: id})
		f.check("SELECT count(*)=1 AND bool_and(id=$1) FROM control_points WHERE is_primary", id)
	}
	f.run(f.manager, command(project, production.Record{RecordType: "primary", ControlID: uuid.NewString()}), access.ErrNotFound)
	d, err := f.store.Project(f.ctx, f.manager, f.north, project.ID)
	require.NoError(t, err)
	require.Len(t, d.Production.Records, 5)
	var primary string
	for _, r := range d.Production.Records {
		switch r.RecordType {
		case "control":
			if *r.IsPrimary {
				primary = r.PointNumber
			}
		case "recording":
			require.Equal(t, "0006", r.Book)
			require.Equal(t, "001", r.Page)
			require.Equal(t, version, r.DocumentVersionID)
		case "adjoiner":
			require.Equal(t, "000123", r.ParcelReference)
		case "link":
			require.Equal(t, link, r)
		}
	}
	require.Equal(t, "0102", primary)
}
