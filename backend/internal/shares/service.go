package shares

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/approvals"
	"github.com/mirceanton/a2a-harness/backend/internal/chats"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type service struct {
	pool     *pgxpool.Pool
	q        *db.Queries
	logger   *slog.Logger
	identity func(context.Context) (uuid.UUID, error)
	download func(http.ResponseWriter, *http.Request, db.Attachment)
}

var errNotFound = connect.NewError(connect.CodeNotFound, errors.New("chat or share not found"))

func pg(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

func parseID(value string) (pgtype.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return pgtype.UUID{}, errNotFound
	}
	return pg(id), nil
}

func (s *service) caller(ctx context.Context) (pgtype.UUID, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return pgtype.UUID{}, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in required"))
	}
	return pg(id), nil
}

func (s *service) rpcError(ctx context.Context, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	s.logger.ErrorContext(ctx, "share operation failed", "error", err)
	return connect.NewError(connect.CodeInternal, errors.New("share operation failed"))
}

func (s *service) CreateShare(ctx context.Context, req *connect.Request[harnessv1.CreateShareRequest]) (*connect.Response[harnessv1.CreateShareResponse], error) {
	owner, err := s.caller(ctx)
	if err != nil {
		return nil, err
	}
	thread, err := parseID(req.Msg.GetChatId())
	if err != nil {
		return nil, err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	// All source reads and writes see one point in time, including approval states.
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)
	source, err := chats.ReadOwnedSnapshot(ctx, q, owner, thread)
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	options := req.Msg.GetOptions()
	if options == nil {
		options = &harnessv1.ShareOptions{}
	}
	decisions, err := approvals.ReadThreadSnapshot(ctx, q, owner, thread, options.GetIncludePendingApprovals())
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	view := projectSnapshot(source, decisions, options)
	var grants []pgtype.UUID
	if options.GetIncludeAttachments() {
		grants, err = captureAttachments(ctx, q, view, owner, thread, id)
		if err != nil {
			return nil, s.rpcError(ctx, err)
		}
	}
	snapshot, err := protojson.Marshal(view)
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	rawOptions, err := protojson.Marshal(options)
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	row, err := q.CreateShare(ctx, db.CreateShareParams{ID: pg(id), OwnerID: owner, ThreadID: thread, Snapshot: snapshot, Options: rawOptions})
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	for _, file := range grants {
		if err := q.AddShareAttachment(ctx, db.AddShareAttachmentParams{ShareID: row.ID, AttachmentID: file}); err != nil {
			return nil, s.rpcError(ctx, err)
		}
	}
	if err := audit(ctx, q, owner, row.ID, "share.create"); err != nil {
		return nil, s.rpcError(ctx, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, s.rpcError(ctx, err)
	}
	return connect.NewResponse(&harnessv1.CreateShareResponse{
		Share: shareMetadata(row.ID, row.ThreadID, options, row.CreatedAt, row.RevokedAt),
	}), nil
}

func (s *service) ListShares(ctx context.Context, req *connect.Request[harnessv1.ListSharesRequest]) (*connect.Response[harnessv1.ListSharesResponse], error) {
	owner, err := s.caller(ctx)
	if err != nil {
		return nil, err
	}
	thread, err := parseID(req.Msg.GetChatId())
	if err != nil {
		return nil, err
	}
	size := req.Msg.GetPageSize()
	if size == 0 {
		size = 25
	}
	if size < 0 || size > 100 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("page_size must be between 0 and 100"))
	}
	params := db.ListOwnedSharesParams{OwnerID: owner, ThreadID: thread, PageSize: size + 1}
	if token := req.Msg.GetPageToken(); token != "" {
		params.AfterID, err = parseID(token)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid page token"))
		}
	}
	if _, err := s.q.GetOwnedThread(ctx, db.GetOwnedThreadParams{ID: thread, OwnerID: owner}); err != nil {
		return nil, s.rpcError(ctx, err)
	}
	rows, err := s.q.ListOwnedShares(ctx, params)
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	resp := &harnessv1.ListSharesResponse{}
	if len(rows) > int(size) {
		rows = rows[:size]
		resp.NextPageToken = uuid.UUID(rows[len(rows)-1].ID.Bytes).String()
	}
	for _, row := range rows {
		options := &harnessv1.ShareOptions{}
		if err := protojson.Unmarshal(row.Options, options); err != nil {
			return nil, s.rpcError(ctx, err)
		}
		resp.Shares = append(resp.Shares, shareMetadata(row.ID, row.ThreadID, options, row.CreatedAt, row.RevokedAt))
	}
	return connect.NewResponse(resp), nil
}

func shareMetadata(id, thread pgtype.UUID, options *harnessv1.ShareOptions, created, revoked pgtype.Timestamptz) *harnessv1.Share {
	out := &harnessv1.Share{
		Id: uuid.UUID(id.Bytes).String(), ChatId: uuid.UUID(thread.Bytes).String(), Options: options,
		CreatedAt: timestamppb.New(created.Time),
	}
	if revoked.Valid {
		out.RevokedAt = timestamppb.New(revoked.Time)
	} else {
		out.Url = "/share/" + out.Id
	}
	return out
}

func (s *service) RevokeShare(ctx context.Context, req *connect.Request[harnessv1.RevokeShareRequest]) (*connect.Response[harnessv1.RevokeShareResponse], error) {
	owner, err := s.caller(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID(req.Msg.GetShareId())
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)
	changed, err := q.RevokeOwnedShare(ctx, db.RevokeOwnedShareParams{ID: id, OwnerID: owner})
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	if changed == 0 {
		// Owner retries (including concurrent revokes) succeed without a second audit entry.
		revoked, err := q.GetOwnedShareRevocation(ctx, db.GetOwnedShareRevocationParams{ID: id, OwnerID: owner})
		if err != nil {
			return nil, s.rpcError(ctx, err)
		}
		if !revoked.Valid {
			return nil, errNotFound
		}
		return connect.NewResponse(&harnessv1.RevokeShareResponse{}), nil
	}
	if err := q.RemoveShareAttachments(ctx, id); err != nil {
		return nil, s.rpcError(ctx, err)
	}
	if err := audit(ctx, q, owner, id, "share.revoke"); err != nil {
		return nil, s.rpcError(ctx, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, s.rpcError(ctx, err)
	}
	return connect.NewResponse(&harnessv1.RevokeShareResponse{}), nil
}

func (s *service) GetSharedView(ctx context.Context, req *connect.Request[harnessv1.GetSharedViewRequest]) (*connect.Response[harnessv1.GetSharedViewResponse], error) {
	if _, err := s.caller(ctx); err != nil {
		return nil, err
	}
	id, err := parseID(req.Msg.GetShareId())
	if err != nil {
		return nil, err
	}
	raw, err := s.q.GetActiveShare(ctx, id)
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}
	view := &harnessv1.GetSharedViewResponse{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(raw, view); err != nil {
		return nil, s.rpcError(ctx, err)
	}
	return connect.NewResponse(view), nil
}

func audit(ctx context.Context, q *db.Queries, actor, share pgtype.UUID, action string) error {
	_, err := q.CreateAuditLogEntry(ctx, db.CreateAuditLogEntryParams{
		ActorID: actor, Action: action, SubjectType: "share", SubjectID: uuid.UUID(share.Bytes).String(), Details: []byte("{}"),
	})
	return err
}
