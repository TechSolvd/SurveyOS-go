package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres/sqlcgen"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (s *Store) authorize(ctx context.Context, hash [32]byte, office, permission string) (string, error) {
	p, err := s.Current(ctx, hash)
	if err != nil {
		return "", err
	}
	if !p.Allows(office, permission) {
		return "", access.ErrForbidden
	}
	return p.StaffID, nil
}

// Members returns only staff provisioned for this office, including ended memberships.
func (s *Store) Members(ctx context.Context, hash [32]byte, office string) ([]access.Member, error) {
	if _, err := s.authorize(ctx, hash, office, "grants.manage"); err != nil {
		return nil, err
	}
	rows, err := sqlcgen.New(s.db).Members(ctx, sqlcgen.MembersParams{OfficeID: office, TokenHash: hash[:]})
	if err != nil {
		return nil, err
	}
	members := make([]access.Member, len(rows))
	for i, row := range rows {
		members[i] = access.Member(row)
	}
	return members, nil
}

// Events returns the latest 25 scoped summaries. No raw audit facts leave storage.
func (s *Store) Events(ctx context.Context, hash [32]byte, office string) ([]access.Event, error) {
	if _, err := s.authorize(ctx, hash, office, "audit.read"); err != nil {
		return nil, err
	}
	rows, err := sqlcgen.New(s.db).Events(ctx, sqlcgen.EventsParams{OfficeID: office, TokenHash: hash[:]})
	if err != nil {
		return nil, err
	}
	events := make([]access.Event, len(rows))
	for i, row := range rows {
		events[i] = access.Event{ID: row.ID, Action: row.Action, Outcome: row.Outcome, OccurredAt: row.OccurredAt.Time.UTC()}
	}
	return events, nil
}

func validID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

// Canonical roles make the command independent of array order. The request
// correlation ID changes on retries and is deliberately outside the digest.
func roleDigest(cmd *access.ChangeRoles) ([32]byte, error) {
	key, err := uuid.Parse(cmd.Key)
	if err != nil || key.Version() != 4 || key.Variant() != uuid.RFC4122 || key.String() != cmd.Key ||
		!validID(cmd.OfficeID) || !validID(cmd.StaffID) || !validID(cmd.RequestID) ||
		cmd.Version <= 0 || cmd.Roles == nil || len(cmd.Roles) > 5 {
		return [32]byte{}, access.ErrInvalid
	}
	cmd.Roles = slices.Clone(cmd.Roles)
	slices.Sort(cmd.Roles)
	for i, role := range cmd.Roles {
		switch role {
		case "employee", "coordinator", "administrator", "billing", "auditor":
		default:
			return [32]byte{}, access.ErrInvalid
		}
		if i > 0 && cmd.Roles[i-1] == role {
			return [32]byte{}, access.ErrInvalid
		}
	}
	fields := []string{cmd.OfficeID, cmd.StaffID, strconv.FormatInt(cmd.Version, 10), strings.Join(cmd.Roles, ",")}
	return sha256.Sum256([]byte(strings.Join(fields, "|"))), nil
}

type beginner interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

// ChangeRoles serializes each actor/key and locks the office before either
// staff row. Only retry PostgreSQL's explicit transaction-abort outcomes.
func (s *Store) ChangeRoles(ctx context.Context, hash [32]byte, cmd access.ChangeRoles) (int64, error) {
	digest, err := roleDigest(&cmd)
	if err != nil {
		return 0, err
	}
	db, ok := s.db.(beginner)
	if !ok {
		return 0, errors.New("grant changes require transactions")
	}
	for attempt := 0; ; attempt++ {
		var version int64
		err = pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			var changeErr error
			version, changeErr = changeRoles(ctx, tx, hash, cmd, digest)
			return changeErr
		})
		if err == nil {
			return version, nil
		}
		var pgErr *pgconn.PgError
		if attempt == 2 || ctx.Err() != nil || !errors.As(err, &pgErr) || (pgErr.Code != "40001" && pgErr.Code != "40P01") {
			return 0, err
		}
	}
}

func lockRoleChange(ctx context.Context, tx pgx.Tx, hash [32]byte, cmd access.ChangeRoles) (string, error) {
	store := New(tx)
	actor, err := store.authorize(ctx, hash, cmd.OfficeID, "grants.manage")
	if err != nil {
		return "", err
	}
	q := sqlcgen.New(tx)
	lock := sha256.Sum256([]byte(actor + "|grants.replace|" + cmd.Key))
	if err = q.LockRoleCommand(ctx, int64(binary.BigEndian.Uint64(lock[:8]))); err != nil {
		return "", err
	}
	if _, err = q.LockOffice(ctx, cmd.OfficeID); err != nil {
		return "", err
	}
	locked, err := q.LockStaff(ctx, sqlcgen.LockStaffParams{OfficeID: cmd.OfficeID, ActorID: actor, TargetID: cmd.StaffID})
	if err != nil {
		return "", err
	}
	_, err = q.LockActorSession(ctx, hash[:])
	if errors.Is(err, pgx.ErrNoRows) {
		return "", access.ErrRejected
	}
	if err != nil {
		return "", err
	}
	fresh, err := store.authorize(ctx, hash, cmd.OfficeID, "grants.manage")
	if err != nil {
		return "", err
	}
	if fresh != actor || !slices.Contains(locked, actor) {
		return "", access.ErrRejected
	}
	return actor, nil
}

func changeRoles(ctx context.Context, tx pgx.Tx, hash [32]byte, cmd access.ChangeRoles, digest [32]byte) (int64, error) {
	actor, err := lockRoleChange(ctx, tx, hash, cmd)
	if err != nil {
		return 0, err
	}
	q := sqlcgen.New(tx)
	// Authorize the actor on every attempt. Target disablement prevents
	// new writes but cannot erase the result of a committed command.
	// The deletion statement is the single database cutoff for this
	// attempt. Do not apply a second time predicate to the surviving row.
	key := sqlcgen.RoleReceiptParams{ActorID: actor, RequestKey: cmd.Key}
	if err = q.DeleteExpiredRoleReceipt(ctx, sqlcgen.DeleteExpiredRoleReceiptParams(key)); err != nil {
		return 0, err
	}
	receipt, err := q.RoleReceipt(ctx, key)
	if err == nil {
		if !bytes.Equal(receipt.RequestHash, digest[:]) {
			return 0, access.ErrConflict
		}
		return receipt.ResultVersion, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	target, err := q.RoleTarget(ctx, sqlcgen.RoleTargetParams{OfficeID: cmd.OfficeID, StaffID: cmd.StaffID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, access.ErrNotFound
	}
	if err != nil {
		return 0, err
	}

	if target.Version != cmd.Version {
		return 0, access.ErrStale
	}
	version := target.Version
	if !slices.Equal(target.Roles, cmd.Roles) || target.Ended != (len(cmd.Roles) == 0) {
		if err = checkAdmin(ctx, q, actor, cmd, target.Roles); err != nil {
			return 0, err
		}
		version, err = replaceGrants(ctx, q, cmd)
		if err != nil {
			return 0, err
		}
		if err = revokeWork(ctx, tx, actor, cmd, target.Roles); err != nil {
			return 0, err
		}
	}
	facts, err := json.Marshal(map[string][]string{"before": target.Roles, "after": cmd.Roles})
	if err != nil {
		return 0, err
	}
	err = q.AppendRoleEvent(ctx, sqlcgen.AppendRoleEventParams{
		RequestID: cmd.RequestID, ActorID: actor, OfficeID: cmd.OfficeID, TargetID: cmd.StaffID, Version: version, Facts: facts,
	})
	if err != nil {
		return 0, err
	}
	err = q.SaveRoleReceipt(ctx, sqlcgen.SaveRoleReceiptParams{
		ActorID: actor, RequestKey: cmd.Key, RequestHash: digest[:], TargetID: cmd.StaffID, Version: version,
	})
	return version, err
}

func checkAdmin(ctx context.Context, q *sqlcgen.Queries, actor string, cmd access.ChangeRoles, before []string) error {
	if actor == cmd.StaffID {
		for _, role := range cmd.Roles {
			if !slices.Contains(before, role) {
				return access.ErrForbidden
			}
		}
	}
	if slices.Contains(before, "administrator") && !slices.Contains(cmd.Roles, "administrator") {
		other, err := q.HasOtherAdministrator(ctx, sqlcgen.HasOtherAdministratorParams{OfficeID: cmd.OfficeID, StaffID: cmd.StaffID})
		if err != nil {
			return err
		}
		if !other {
			return access.ErrConflict
		}
	}
	return nil
}

func replaceGrants(ctx context.Context, q *sqlcgen.Queries, cmd access.ChangeRoles) (int64, error) {
	version, err := q.BumpStaff(ctx, sqlcgen.BumpStaffParams{StaffID: cmd.StaffID, ExpectedVersion: cmd.Version})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, access.ErrStale
	}
	if err != nil {
		return 0, err
	}
	n, err := q.SetMembership(ctx, sqlcgen.SetMembershipParams{OfficeID: cmd.OfficeID, StaffID: cmd.StaffID, Ended: len(cmd.Roles) == 0})
	if err != nil {
		return 0, err
	}
	if n != 1 {
		return 0, access.ErrNotFound
	}
	if err = q.RemoveGrants(ctx, sqlcgen.RemoveGrantsParams{OfficeID: cmd.OfficeID, StaffID: cmd.StaffID}); err != nil {
		return 0, err
	}
	if err = q.AddGrants(ctx, sqlcgen.AddGrantsParams{OfficeID: cmd.OfficeID, StaffID: cmd.StaffID, Roles: cmd.Roles}); err != nil {
		return 0, err
	}
	return version, q.RevokeStaffSessions(ctx, cmd.StaffID)
}

// Compare the previous and final sets so replacing an unrelated role cannot
// unassign employees who keep their duties.
func revokeWork(ctx context.Context, tx pgx.Tx, actor string, cmd access.ChangeRoles, before []string) error {
	lost := func(role string) bool {
		return slices.Contains(before, role) && !slices.Contains(cmd.Roles, role)
	}
	removeDuties := len(cmd.Roles) == 0 || lost("employee")
	if !removeDuties && !lost("coordinator") {
		return nil
	}
	_, err := tx.Exec(ctx, "SELECT revoke_work_access($1,$2,$3,$4,$5)",
		cmd.StaffID, cmd.OfficeID, actor, cmd.RequestID, removeDuties)
	return err
}
