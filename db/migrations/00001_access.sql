-- +goose Up
CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    disabled_at timestamptz CHECK (isfinite(disabled_at))
);

CREATE TABLE external_identities (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    issuer text COLLATE "C" NOT NULL CHECK (issuer ~ '^[^[:space:]]+$'),
    subject text COLLATE "C" NOT NULL CHECK (subject ~ '^[^[:space:]](.*[^[:space:]])?$'),
    user_id uuid NOT NULL REFERENCES users (id),
    revoked_at timestamptz CHECK (isfinite(revoked_at)),
    UNIQUE (issuer, subject)
);
CREATE INDEX external_identities_user ON external_identities (user_id);

CREATE TABLE staff (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL UNIQUE REFERENCES users (id),
    display_name text NOT NULL CHECK (display_name ~ '^[^[:space:]](.*[^[:space:]])?$'),
    disabled_at timestamptz CHECK (isfinite(disabled_at)),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0)
);

CREATE TABLE offices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code text NOT NULL UNIQUE CHECK (code = upper(code) AND code ~ '^[^[:space:]]+$'),
    name text NOT NULL CHECK (name ~ '^[^[:space:]](.*[^[:space:]])?$'),
    time_zone text NOT NULL CHECK (time_zone ~ '^[^[:space:]]+$'),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0)
);

CREATE TABLE memberships (
    office_id uuid NOT NULL REFERENCES offices (id),
    staff_id uuid NOT NULL REFERENCES staff (id),
    ended_at timestamptz CHECK (isfinite(ended_at)),
    PRIMARY KEY (office_id, staff_id)
);
CREATE INDEX memberships_by_staff ON memberships (staff_id, office_id);

CREATE TABLE roles (
    code text PRIMARY KEY CHECK (code IN ('administrator', 'coordinator', 'employee', 'billing', 'auditor'))
);

CREATE TABLE permissions (
    code text PRIMARY KEY CHECK (code ~ '^[a-z]+([.][a-z]+)+$')
);

CREATE TABLE role_permissions (
    role_code text NOT NULL REFERENCES roles (code),
    permission_code text NOT NULL REFERENCES permissions (code),
    PRIMARY KEY (role_code, permission_code)
);

CREATE TABLE role_grants (
    office_id uuid NOT NULL,
    staff_id uuid NOT NULL,
    role_code text NOT NULL REFERENCES roles (code),
    PRIMARY KEY (office_id, staff_id, role_code),
    FOREIGN KEY (office_id, staff_id) REFERENCES memberships (office_id, staff_id)
);

-- Access policy only. Operator-reviewed bindings and grants are provisioned separately.
INSERT INTO roles (code) VALUES ('administrator'), ('coordinator'), ('employee'), ('billing'), ('auditor');
INSERT INTO permissions (code) VALUES ('grants.manage'), ('dashboard.read'), ('billing.read'), ('audit.read');
INSERT INTO role_permissions (role_code, permission_code) VALUES
    ('administrator', 'grants.manage'),
    ('coordinator', 'dashboard.read'),
    ('employee', 'dashboard.read'),
    ('billing', 'billing.read'),
    ('auditor', 'audit.read');

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    identity_id uuid NOT NULL REFERENCES external_identities (id),
    staff_id uuid NOT NULL REFERENCES staff (id),
    staff_version bigint NOT NULL CHECK (staff_version > 0),
    created_at timestamptz NOT NULL CHECK (isfinite(created_at)),
    last_used_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL CHECK (isfinite(expires_at)),
    revoked_at timestamptz CHECK (isfinite(revoked_at)),
    CHECK (created_at <= last_used_at AND last_used_at < expires_at),
    CHECK (expires_at <= created_at + interval '8 hours')
);
CREATE INDEX sessions_staff ON sessions (staff_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);

CREATE VIEW employee_scope AS
SELECT e.id AS identity_id, e.issuer, e.subject, e.user_id, s.id AS staff_id,
       s.version AS staff_version, s.display_name,
       m.office_id, o.name AS office_name, g.role_code, p.permission_code
FROM external_identities e
JOIN users u ON u.id = e.user_id
JOIN staff s ON s.user_id = u.id
JOIN memberships m ON m.staff_id = s.id
JOIN offices o ON o.id = m.office_id
JOIN role_grants g ON (g.office_id, g.staff_id) = (m.office_id, m.staff_id)
JOIN role_permissions p ON p.role_code = g.role_code
WHERE e.revoked_at IS NULL AND u.disabled_at IS NULL AND s.disabled_at IS NULL
  AND m.ended_at IS NULL;

CREATE VIEW current_employee_scope AS
SELECT t.token_hash, e.user_id, e.staff_id, e.display_name, e.office_id, e.office_name,
       e.role_code, e.permission_code
FROM sessions t
JOIN employee_scope e ON e.identity_id = t.identity_id
    AND e.staff_id = t.staff_id AND e.staff_version = t.staff_version
WHERE t.revoked_at IS NULL AND t.last_used_at <= statement_timestamp()
    AND t.expires_at > statement_timestamp()
    AND t.last_used_at > statement_timestamp() - interval '30 minutes';

-- +goose Down
DROP VIEW current_employee_scope;
DROP VIEW employee_scope;
DROP TABLE sessions;
DROP TABLE role_grants, role_permissions, roles, permissions;
DROP TABLE memberships, offices, staff, external_identities, users;
