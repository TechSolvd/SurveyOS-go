package production

import (
	"context"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/jackc/pgx/v5"
)

// Save runs on the caller's transaction after authorization, assignment locks
// and the project version check. All child relationships include the parent.
func Save(ctx context.Context, tx pgx.Tx, project string, r Record) (string, error) {
	var id string
	save := func(statement string, args ...any) (string, error) {
		err := tx.QueryRow(ctx, statement, args...).Scan(&id)
		return id, err
	}
	switch r.RecordType {
	case "research":
		return save(`INSERT INTO research_items(project_id,topic,status,finding,source,checked_by)
            SELECT $1,$2,$3,NULLIF($4,''),NULLIF($5,''),NULLIF($6,'')::uuid
            WHERE $6='' OR EXISTS(SELECT FROM project_assignments WHERE project_id=$1 AND staff_id=NULLIF($6,'')::uuid)
            ON CONFLICT (project_id,topic) DO UPDATE SET status=EXCLUDED.status,finding=EXCLUDED.finding,
                source=EXCLUDED.source,checked_by=EXCLUDED.checked_by RETURNING id::text`,
			project, r.Topic, r.Status, r.Finding, r.Source, r.CheckedByID)
	case "recording":
		if r.DocumentID != "" {
			var version string
			err := tx.QueryRow(ctx, `SELECT v.id::text FROM documents d JOIN document_versions v ON v.document_id=d.id
                WHERE d.project_id=$1 AND d.category='operational' AND d.id=$2 AND v.id=$3
                AND v.available AND v.integrity IN ('verified','unchecked') FOR SHARE OF v`, project, r.DocumentID, r.DocumentVersionID).Scan(&version)
			if err != nil {
				return "", err
			}
		}
		return save(`INSERT INTO recording_references(project_id,kind,jurisdiction,book,page,instrument,recorded_on,source,document_id,document_version_id)
            VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),NULLIF($6,''),NULLIF($7,'')::date,$8,NULLIF($9,'')::uuid,NULLIF($10,'')::uuid)
            RETURNING id::text`, project, r.Kind, r.Jurisdiction, r.Book, r.Page, r.Instrument, r.RecordedOn, r.Source, r.DocumentID, r.DocumentVersionID)
	case "adjoiner":
		return save(`INSERT INTO adjoiners(project_id,owner_name,parcel_reference,address,zoning,lot,subdivision,source)
            VALUES($1,$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),NULLIF($6,''),NULLIF($7,''),$8) RETURNING id::text`,
			project, r.OwnerName, r.ParcelReference, r.Address, r.Zoning, r.Lot, r.Subdivision, r.Source)
	case "link":
		return save(`INSERT INTO adjoiner_references(project_id,adjoiner_id,recording_id)
            SELECT a.project_id,a.id,b.id FROM adjoiners a JOIN recording_references b USING(project_id)
            WHERE a.project_id=$1 AND a.id=$2 AND b.id=$3 RETURNING adjoiner_id::text`, project, r.AdjoinerID, r.RecordingID)
	case "control":
		return save(`INSERT INTO control_points(project_id,point_number,marker,northing,easting,elevation,system_name,
            horizontal_datum,vertical_datum,geoid_model,scale_factor,units,observed_on,source)
            VALUES($1,$2,NULLIF($3,''),$4::text::numeric,$5::text::numeric,NULLIF($6,'')::numeric,$7,$8,
                NULLIF($9,''),NULLIF($10,''),NULLIF($11,'')::numeric,$12,NULLIF($13,'')::date,$14) RETURNING id::text`,
			project, r.PointNumber, r.Marker, r.Northing, r.Easting, r.Elevation, r.SystemName, r.HorizontalDatum, r.VerticalDatum,
			r.GeoidModel, r.ScaleFactor, r.Units, r.ObservedOn, r.Source)
	case "primary":
		// Clear first to satisfy the immediate partial unique index. A missing
		// or foreign control rolls this update back with the parent mutation.
		if _, err := tx.Exec(ctx, "UPDATE control_points SET is_primary=false WHERE project_id=$1 AND is_primary", project); err != nil {
			return "", err
		}
		return save(`UPDATE control_points SET is_primary=true WHERE project_id=$1 AND id=$2 RETURNING id::text`, project, r.ControlID)
	case "note":
		return save(`INSERT INTO project_notes(project_id,kind,position,body) VALUES($1,$2,$3,$4) RETURNING id::text`, project, r.Kind, r.Position, r.Body)
	case "legend":
		return save(`INSERT INTO legend_entries(project_id,code,symbol,label) VALUES($1,$2,NULLIF($3,''),$4) RETURNING id::text`, project, r.Code, r.Symbol, r.Label)
	case "limits":
		return save(`INSERT INTO area_limits(project_id,watershed,lot_sqft,allowed_sqft,allowed_percent,source)
            VALUES($1,NULLIF($2,''),$3::text::numeric,NULLIF($4,'')::numeric,NULLIF($5,'')::numeric,$6)
            ON CONFLICT (project_id) DO UPDATE SET watershed=EXCLUDED.watershed,lot_sqft=EXCLUDED.lot_sqft,
            allowed_sqft=EXCLUDED.allowed_sqft,allowed_percent=EXCLUDED.allowed_percent,source=EXCLUDED.source
            RETURNING project_id::text`, project, r.Watershed, r.LotSqft, r.AllowedSqft, r.AllowedPercent, r.Source)
	case "surface":
		return save(`INSERT INTO area_items(project_id,category,description,area_sqft,included)
            SELECT project_id,$2,$3,$4::text::numeric,$5 FROM area_limits WHERE project_id=$1 RETURNING id::text`,
			project, r.Category, r.Description, r.AreaSqft, *r.Included)
	case "include":
		return save(`UPDATE area_items SET included=$3 WHERE project_id=$1 AND id=$2 RETURNING id::text`, project, r.SurfaceID, *r.Included)
	}
	return "", access.ErrInvalid
}
