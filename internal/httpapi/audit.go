package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/google/uuid"
)

type Audit interface {
	Failure(context.Context, access.Failure) error
}

type responseStatus struct {
	http.ResponseWriter
	status        int
	storageAction string
}

func (w *responseStatus) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseStatus) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func localID(input string) string {
	id, err := uuid.Parse(input)
	if err != nil {
		return ""
	}
	return id.String()
}

func (s *server) observe(r *http.Request, w *responseStatus) {
	if w.status < 400 {
		return
	}
	f := access.Failure{RequestID: w.Header().Get("X-Request-ID"), Outcome: "failed", Reason: "http_" + strconv.Itoa(w.status)}
	if w.status == 401 || w.status == 403 {
		f.Outcome = "denied"
	}
	switch r.URL.Path {
	case "/auth/login", "/auth/callback":
		f.Action = "session.open"
	case "/api/v1/logout":
		f.Action = "session.revoke"
	case "/api/v1/me":
		if token(r, sessionCookie) == "" {
			return
		}
		f.Action = "session.read"
	case "/api/v1/leads":
		f.Action = "leads.read"
	case "/api/v1/storage":
		f.Action = "storage.access"
		if w.storageAction != "" {
			f.Action = "storage." + w.storageAction
		}
	case "/api/v1/clients":
		f.Action = "clients.read"
	case "/api/v1/workers":
		f.Action = "workers.read"
	case "/api/v1/visits":
		f.Action = "visits.read"
	case "/api/v1/issues":
		f.Action = "issues.read"
	case "/api/v1/billable-effort":
		f.Action = "billable-effort.read"
	case "/api/v1/billing":
		f.Action = "billing.read"
	case "/api/v1/dashboard":
		f.Action = "dashboard.read"
	case "/api/v1/members":
		f.Action = "grants.read"
	case "/api/v1/audit":
		f.Action = "audit.read"
	default:
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) == 6 && strings.HasPrefix(r.URL.Path, "/api/v1/leads/") && parts[5] == "conversion" {
			f.Action = "lead.convert"
			f.OfficeID = localID(r.URL.Query().Get("officeId"))
			break
		}
		if len(parts) >= 9 && parts[3] == "offices" && parts[7] == "documents" {
			f.Action = "document.access"
			f.OfficeID = localID(parts[4])
			break
		}
		if len(parts) == 5 && strings.HasPrefix(r.URL.Path, "/api/v1/projects/") {
			f.Action = "project.read"
			break
		}
		if len(parts) == 7 && strings.HasPrefix(r.URL.Path, "/api/v1/offices/") && parts[5] == "commands" {
			if _, ok := shapes[parts[6]]; !ok {
				return
			}
			f.Action = parts[6]
			f.OfficeID = localID(parts[4])
			break
		}
		if len(parts) != 8 || !strings.HasPrefix(r.URL.Path, "/api/v1/offices/") || parts[5] != "members" || parts[7] != "roles" {
			return
		}
		f.Action = "grants.replace"
		f.OfficeID = localID(parts[4])
		f.TargetID = localID(parts[6])
	}
	if f.Action != "session.open" {
		f.SessionHash = sessionHash(r)
		if strings.HasSuffix(f.Action, ".read") && f.Action != "session.read" {
			f.OfficeID = localID(r.URL.Query().Get("officeId"))
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	if err := s.audit.Failure(ctx, f); err != nil {
		log.Printf("failure audit unavailable request_id=%s", f.RequestID)
	}
}

// Classify only known failures. Database and identity errors may include
// credentials or upstream payloads, so never log their text.
func failureClass(err error) string {
	var db interface{ SQLState() string }
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, access.ErrUnavailable):
		return "provider"
	case errors.As(err, &db):
		switch db.SQLState() {
		case "42501":
			return "database_permissions"
		case "55P03":
			return "lock_unavailable"
		case "40P01":
			return "deadlock"
		case "40001":
			return "serialization"
		case "57014":
			return "query_canceled"
		}
	}
	return "database"
}

func reportStatus(w http.ResponseWriter, status int, err error) int {
	if status == http.StatusServiceUnavailable {
		log.Printf("service unavailable request_id=%s class=%s", w.Header().Get("X-Request-ID"), failureClass(err))
	}
	return status
}
