-- +goose Up
CREATE TABLE research_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects(id),
    topic text NOT NULL CHECK (btrim(topic)<>''),
    UNIQUE(project_id,topic),
    status text NOT NULL CHECK (status IN ('not_started','in_progress','needs_review','complete','not_applicable')),
    finding text,
    source text,
    checked_by uuid REFERENCES staff(id),
    CHECK (status <> 'complete' OR (checked_by IS NOT NULL AND source IS NOT NULL AND btrim(source)<>''))
);
CREATE TABLE recording_references (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects(id),
    UNIQUE(project_id,id),
    kind text NOT NULL CHECK (btrim(kind)<>''),
    jurisdiction text NOT NULL CHECK (btrim(jurisdiction)<>''),
    book text CHECK (btrim(book)<>''),
    page text CHECK (btrim(page)<>''),
    instrument text CHECK (btrim(instrument)<>''),
    CHECK ((book IS NULL)=(page IS NULL) AND (book IS NOT NULL OR instrument IS NOT NULL)),
    recorded_on date CHECK (isfinite(recorded_on)),
    source text NOT NULL CHECK (btrim(source)<>''),
    document_id uuid,
    document_version_id uuid,
    category text NOT NULL DEFAULT 'operational' CHECK (category='operational'),
    available boolean NOT NULL DEFAULT true CHECK (available),
    CHECK ((document_id IS NULL)=(document_version_id IS NULL)),
    FOREIGN KEY (project_id,category,document_id) REFERENCES documents(project_id,category,id),
    CONSTRAINT recording_requires_ready FOREIGN KEY (document_id,document_version_id,available) REFERENCES document_versions(document_id,id,available)
);
CREATE INDEX recording_versions ON recording_references(document_version_id);
CREATE TABLE adjoiners (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects(id),
    UNIQUE(project_id,id),
    owner_name text NOT NULL CHECK (btrim(owner_name)<>''),
    parcel_reference text,
    address text,
    zoning text,
    lot text,
    subdivision text,
    source text NOT NULL CHECK (btrim(source)<>'')
);
CREATE TABLE adjoiner_references (
    project_id uuid NOT NULL,
    adjoiner_id uuid NOT NULL,
    recording_id uuid NOT NULL,
    PRIMARY KEY(adjoiner_id,recording_id),
    FOREIGN KEY(project_id,adjoiner_id) REFERENCES adjoiners(project_id,id),
    FOREIGN KEY(project_id,recording_id) REFERENCES recording_references(project_id,id)
);
CREATE TABLE control_points (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects(id),
    point_number text NOT NULL CHECK (btrim(point_number)<>''),
    UNIQUE(project_id,point_number),
    marker text,
    northing numeric NOT NULL CHECK (northing > '-Infinity' AND northing < 'Infinity'),
    easting numeric NOT NULL CHECK (easting > '-Infinity' AND easting < 'Infinity'),
    elevation numeric CHECK (elevation > '-Infinity' AND elevation < 'Infinity'),
    system_name text NOT NULL CHECK (btrim(system_name)<>''),
    horizontal_datum text NOT NULL CHECK (btrim(horizontal_datum)<>''),
    vertical_datum text CHECK (btrim(vertical_datum)<>''),
    CHECK (elevation IS NULL OR vertical_datum IS NOT NULL),
    geoid_model text,
    scale_factor numeric CHECK (scale_factor>0 AND scale_factor<'Infinity'),
    units text NOT NULL CHECK (btrim(units)<>''),
    observed_on date CHECK (isfinite(observed_on)),
    source text NOT NULL CHECK (btrim(source)<>''),
    is_primary boolean NOT NULL DEFAULT false
);
CREATE UNIQUE INDEX primary_control ON control_points(project_id) WHERE is_primary;
CREATE TABLE project_notes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects(id),
    kind text NOT NULL CHECK (btrim(kind)<>''),
    position integer NOT NULL CHECK (position>0),
    UNIQUE(project_id,position),
    body text NOT NULL CHECK (btrim(body)<>'')
);
CREATE TABLE legend_entries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects(id),
    code text NOT NULL CHECK (btrim(code)<>''),
    UNIQUE(project_id,code),
    symbol text,
    label text NOT NULL CHECK (btrim(label)<>'')
);
CREATE TABLE area_limits (
    project_id uuid PRIMARY KEY REFERENCES projects(id),
    watershed text,
    lot_sqft numeric NOT NULL CHECK (lot_sqft>0 AND lot_sqft<'Infinity'),
    allowed_sqft numeric CHECK (allowed_sqft>=0 AND allowed_sqft<'Infinity'),
    allowed_percent numeric CHECK (allowed_percent BETWEEN 0 AND 100),
    CHECK (num_nonnulls(allowed_sqft,allowed_percent)<=1),
    source text NOT NULL CHECK (btrim(source)<>'')
);
CREATE TABLE area_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES area_limits(project_id),
    category text NOT NULL CHECK (btrim(category)<>''),
    description text NOT NULL CHECK (btrim(description)<>''),
    area_sqft numeric NOT NULL CHECK (area_sqft>=0 AND area_sqft<'Infinity'),
    included boolean NOT NULL
);
CREATE INDEX project_areas ON area_items(project_id);
CREATE VIEW area_totals WITH (security_invoker=true) AS
SELECT a.*, allowance-used_sqft remaining_sqft,
       used_sqft*100/nullif(allowance,0) usage_percent, used_sqft*100/lot_sqft lot_percent
FROM (
    SELECT l.project_id,l.lot_sqft,coalesce(l.allowed_sqft,l.lot_sqft*l.allowed_percent*0.01) allowance,
           coalesce(sum(i.area_sqft) FILTER (WHERE i.included),0) used_sqft
    FROM area_limits l LEFT JOIN area_items i ON l.project_id=i.project_id GROUP BY l.project_id
) a;
REVOKE ALL ON research_items,recording_references,adjoiners,adjoiner_references,
    control_points,project_notes,legend_entries,area_limits,area_items,area_totals FROM PUBLIC;

-- +goose Down
DROP VIEW area_totals;
DROP TABLE area_items,area_limits,legend_entries,project_notes,control_points,adjoiner_references,
    adjoiners,recording_references,research_items;
