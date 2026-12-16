package production

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// Read returns the underlying facts in the authorized project snapshot.
// No drawing summaries, derived percentages or copies of assignments are stored.
func Read(ctx context.Context, tx pgx.Tx, project string) (*Summary, error) {
	var out Summary
	err := tx.QueryRow(ctx, `WITH records AS (
        SELECT jsonb_build_object('recordType','research','id',id,'topic',topic,'status',status,
            'finding',finding,'source',source,'checkedById',checked_by) AS data
            FROM research_items WHERE project_id=$1
        UNION ALL SELECT jsonb_build_object('recordType','recording','id',id,'kind',kind,'jurisdiction',jurisdiction,
            'book',book,'page',page,'instrument',instrument,'source',source,'recordedOn',recorded_on,
            'documentId',document_id,'documentVersionId',document_version_id)
            FROM recording_references WHERE project_id=$1
        UNION ALL SELECT jsonb_build_object('recordType','adjoiner','id',id,'ownerName',owner_name,
            'parcelReference',parcel_reference,'address',address,'zoning',zoning,'lot',lot,'subdivision',subdivision,'source',source)
            FROM adjoiners WHERE project_id=$1
        UNION ALL SELECT jsonb_build_object('recordType','link','adjoinerId',adjoiner_id,'recordingId',recording_id)
            FROM adjoiner_references WHERE project_id=$1
        UNION ALL SELECT jsonb_build_object('recordType','control','id',id,'pointNumber',point_number,'marker',marker,
            'northing',northing::text,'easting',easting::text,'elevation',elevation::text,'systemName',system_name,
            'horizontalDatum',horizontal_datum,'verticalDatum',vertical_datum,'geoidModel',geoid_model,
            'scaleFactor',scale_factor::text,'units',units,'observedOn',observed_on,'source',source,'isPrimary',is_primary)
            FROM control_points WHERE project_id=$1
        UNION ALL SELECT jsonb_build_object('recordType','note','id',id,'kind',kind,'position',position,'body',body)
            FROM project_notes WHERE project_id=$1
        UNION ALL SELECT jsonb_build_object('recordType','legend','id',id,'code',code,'symbol',symbol,'label',label)
            FROM legend_entries WHERE project_id=$1
        UNION ALL SELECT jsonb_build_object('recordType','limits','watershed',watershed,'lotSqft',lot_sqft::text,
            'allowedSqft',allowed_sqft::text,'allowedPercent',allowed_percent::text,'source',source)
            FROM area_limits WHERE project_id=$1
        UNION ALL SELECT jsonb_build_object('recordType','surface','id',id,'category',category,
            'description',description,'areaSqft',area_sqft::text,'included',included)
            FROM area_items WHERE project_id=$1
    )
    SELECT coalesce(jsonb_agg(jsonb_strip_nulls(data) ORDER BY data->>'recordType',data->'position',
            data->>'topic',data->>'code',data->>'pointNumber',data->>'id',data->>'adjoinerId',data->>'recordingId'),'[]'::jsonb),
        (SELECT trim_scale(round(100.0 * count(*) FILTER (WHERE status='complete') /
            nullif(count(*) FILTER (WHERE status<>'not_applicable'),0),2))::text
            FROM research_items WHERE project_id=$1),
        (SELECT jsonb_strip_nulls(jsonb_build_object('lotSqft',trim_scale(lot_sqft)::text,
            'allowance',trim_scale(allowance)::text,'usedSqft',trim_scale(used_sqft)::text,
            'remainingSqft',trim_scale(remaining_sqft)::text,'usagePercent',trim_scale(usage_percent)::text,
            'lotPercent',trim_scale(lot_percent)::text)) FROM area_totals WHERE project_id=$1)
    FROM records`, project).Scan(&out.Records, &out.Readiness, &out.Area)
	return &out, err
}
