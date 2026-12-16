package documents

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCategoryGrants(t *testing.T) {
	for _, tt := range []struct {
		role, permission, category  string
		retire, allowed, assignment bool
	}{
		{"employee", "dashboard.read", "operational", false, true, true},
		{"employee", "dashboard.read", "operational", true, false, false},
		{"employee", "dashboard.read", "proposal", false, false, false},
		{"coordinator", "dashboard.read", "proposal", true, true, false},
		{"coordinator", "dashboard.read", "billing", false, false, false},
		{"billing", "billing.read", "billing", true, true, false},
		{"billing", "billing.read", "operational", false, false, false},
		{"administrator", "grants.manage", "operational", false, false, false},
		{"auditor", "audit.read", "proposal", false, false, false},
	} {
		p := access.Principal{Grants: []access.Grant{
			{OfficeID: "A", Role: tt.role, Permission: tt.permission},
			{OfficeID: "B", Role: "coordinator", Permission: "dashboard.read"},
			{OfficeID: "B", Role: "billing", Permission: "billing.read"},
		}}
		assigned, err := grant(p, "A", tt.category, tt.retire)
		require.Equal(t, tt.allowed, err == nil, tt)
		require.Equal(t, tt.assignment, assigned, tt)
	}
}
func TestCommandIdentity(t *testing.T) {
	q := Query{OfficeID: uuid.NewString(), ProjectID: uuid.NewString(), Category: "operational", Key: uuid.NewString(), RequestID: uuid.NewString(), Title: "First", Filename: "file.png", Expected: 1}
	content := sha256.Sum256([]byte("example"))
	first := q.digest(content)
	q.RequestID = uuid.NewString()
	require.Equal(t, first, q.digest(content))
	require.NotEqual(t, first, q.digest(sha256.Sum256(nil)))
	for _, edit := range []func(*Query){
		func(c *Query) { c.Title = "Second" }, func(c *Query) { c.Filename = "other.png" },
		func(c *Query) { c.Expected++ }, func(c *Query) { c.OfficeID = uuid.NewString() },
		func(c *Query) { c.ProjectID = uuid.NewString() }, func(c *Query) { c.DocumentID = uuid.NewString() },
		func(c *Query) { c.Category = "proposal" }, func(c *Query) { c.VersionID = uuid.NewString() },
	} {
		changed := q
		edit(&changed)
		require.NotEqual(t, first, changed.digest(content))
	}
	require.True(t, validTitle(strings.Repeat("é", 200)))
	for _, s := range []string{"", " ", "title ", "a\nb", "a\x00b", "\xff", strings.Repeat("é", 201)} {
		require.False(t, validTitle(s))
	}
}
