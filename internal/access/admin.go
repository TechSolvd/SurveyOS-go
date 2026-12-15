package access

import (
	"errors"
	"time"
)

var (
	ErrForbidden = errors.New("permission denied")
	ErrConflict  = errors.New("conflicting change")
	ErrStale     = errors.New("stale staff version")
	ErrInvalid   = errors.New("invalid role change")
	ErrNotFound  = errors.New("membership unavailable")
)

// Member is an operator-provisioned staff relationship in one office.
type Member struct {
	StaffID, DisplayName string
	Version              int64
	Roles                []string
	Ended                bool
}

// ChangeRoles replaces one office's grants. An empty set ends membership.
type ChangeRoles struct {
	OfficeID, StaffID, RequestID, Key string
	Version                           int64
	Roles                             []string
}

// Event deliberately excludes identity, session and audit payload details.
type Event struct {
	ID, Action, Outcome string
	OccurredAt          time.Time
}
