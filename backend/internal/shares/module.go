// Package shares publishes immutable chat snapshots to signed-in viewers.
package shares

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/attachments"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
)

const downloadRoute = "/api/shares/"

type Module struct {
	Attachments *attachments.Module
}

func (Module) Name() string { return "shares" }

func (m Module) Register(_ context.Context, d app.Deps, r *app.Registry) error {
	if d.Mode != "api" {
		return nil
	}
	s := &service{
		pool: d.DB.Pool, q: db.New(d.DB.Pool), logger: d.Logger,
		identity: func(ctx context.Context) (uuid.UUID, error) {
			user, ok := auth.FromContext(ctx)
			if !ok {
				return uuid.Nil, errors.New("authentication required")
			}
			return uuid.Parse(user.ID)
		},
	}
	if m.Attachments != nil && m.Attachments.Service != nil {
		s.download = m.Attachments.ServeDownload
	}
	path := "/" + harnessv1connect.ShareServiceName + "/"
	handler := server.ServiceHandler([]connect.ServerInterceptor{auth.Interceptor()}, func(srv *connect.Server) {
		harnessv1connect.RegisterShareServiceHandler(srv, s)
	})
	r.Route("GET "+downloadRoute+"{share}/attachments/{file}", noStore(auth.Require(http.HandlerFunc(s.serveAttachment))), true)
	return r.Service(path, noStore(handler))
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *service) serveAttachment(w http.ResponseWriter, r *http.Request) {
	share, shareErr := parseID(r.PathValue("share"))
	file, fileErr := parseID(r.PathValue("file"))
	if shareErr != nil || fileErr != nil {
		http.NotFound(w, r)
		return
	}
	att, err := s.q.GetSharedAttachment(r.Context(), db.GetSharedAttachmentParams{ShareID: share, AttachmentID: file})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case err != nil:
		s.logger.ErrorContext(r.Context(), "shared attachment lookup failed", "error", err)
		http.Error(w, "attachment lookup failed", http.StatusInternalServerError)
	case s.download == nil:
		http.Error(w, "attachment storage is unavailable", http.StatusServiceUnavailable)
	default:
		s.download(w, r, att)
	}
}
