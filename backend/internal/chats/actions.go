package chats

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// maxTitleRunes caps a manual title.
const maxTitleRunes = 200

// TitleRegenerator requests a new automatic title for a chat. Issue #54's generator (its Config.AutoTitles)
// implements it. RegenerateTitle returns once the request is accepted; the new title is written asynchronously
// and shows up in ListChats, so a slow model never blocks this RPC. The request is an explicit user override of
// the manual-title protection: the implementation must remember it and, when it writes the generated title,
// clear threads.title_manual in the same UPDATE and bump title_revision. The write should be guarded by the
// title_revision read at request time so a rename that lands after the request is not overwritten. The RPC
// itself never touches the title or the marker. Without a regenerator the RPC answers Unimplemented.
type TitleRegenerator interface {
	RegenerateTitle(ctx context.Context, owner, thread uuid.UUID) error
}

// RenameChat sets a manual title. The title is marked manual (threads.title_manual) so automatic title
// generation (#54) does not overwrite it; an explicit RegenerateChatTitle lifts the marker again.
func (s *Service) RenameChat(ctx context.Context, req *harnessv1.RenameChatRequest) (*harnessv1.RenameChatResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.GetTitle())
	if title == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the title is empty")
	}
	if utf8.RuneCountInString(title) > maxTitleRunes {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "the title is too long (at most %d characters)", maxTitleRunes)
	}
	thread, err := s.owned(ctx, s.q, id.UserID, req.GetChatId())
	if err != nil {
		return nil, err
	}
	thread, err = s.q.RenameOwnedThread(ctx, db.RenameOwnedThreadParams{ID: thread.ID, OwnerID: pg(id.UserID), Title: title})
	if err != nil {
		return nil, internal(err)
	}
	return &harnessv1.RenameChatResponse{Chat: protoChat(chatRow{thread: thread})}, nil
}

// ArchiveChat hides the chat from the active history without deleting it. Archiving twice keeps the first
// archive time. The chat stays readable by direct link; sending a message restores it to the active list.
func (s *Service) ArchiveChat(ctx context.Context, req *harnessv1.ArchiveChatRequest) (*harnessv1.ArchiveChatResponse, error) {
	chat, err := s.setArchived(ctx, req.GetChatId(), true)
	if err != nil {
		return nil, err
	}
	return &harnessv1.ArchiveChatResponse{Chat: chat}, nil
}

// UnarchiveChat restores an archived chat to the active history.
func (s *Service) UnarchiveChat(ctx context.Context, req *harnessv1.UnarchiveChatRequest) (*harnessv1.UnarchiveChatResponse, error) {
	chat, err := s.setArchived(ctx, req.GetChatId(), false)
	if err != nil {
		return nil, err
	}
	return &harnessv1.UnarchiveChatResponse{Chat: chat}, nil
}

func (s *Service) setArchived(ctx context.Context, chatID string, archived bool) (*harnessv1.Chat, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	thread, err := s.owned(ctx, s.q, id.UserID, chatID)
	if err != nil {
		return nil, err
	}
	thread, err = s.q.SetThreadArchived(ctx, db.SetThreadArchivedParams{ID: thread.ID, OwnerID: pg(id.UserID), Archived: archived})
	if err != nil {
		return nil, internal(err)
	}
	return protoChat(chatRow{thread: thread}), nil
}

// DeleteChat permanently removes the chat; messages, tasks, approvals and events cascade with it. A chat
// with an open turn is refused: deleting it would leave the running turn writing into nothing.
func (s *Service) DeleteChat(ctx context.Context, req *harnessv1.DeleteChatRequest) (*harnessv1.DeleteChatResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	thread, err := s.owned(ctx, s.q, id.UserID, req.GetChatId())
	if err != nil {
		return nil, err
	}
	if open, err := s.q.HasOpenTask(ctx, thread.ID); err != nil {
		return nil, internal(err)
	} else if open {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "a turn is still running in this chat; cancel it before deleting")
	}
	n, err := s.q.DeleteOwnedThread(ctx, db.DeleteOwnedThreadParams{ID: thread.ID, OwnerID: pg(id.UserID)})
	if err != nil {
		return nil, internal(err)
	}
	if n == 0 {
		return nil, errNotFound // a concurrent delete won
	}
	return &harnessv1.DeleteChatResponse{}, nil
}

// RegenerateChatTitle explicitly requests a new automatic title from the #54 generator (Config.Titles).
// The response returns once the request is accepted; the generator writes the title asynchronously (clearing
// the manual marker atomically with that write) and it appears in ListChats. Without a generator it answers
// Unimplemented.
func (s *Service) RegenerateChatTitle(ctx context.Context, req *harnessv1.RegenerateChatTitleRequest) (*harnessv1.RegenerateChatTitleResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	thread, err := s.owned(ctx, s.q, id.UserID, req.GetChatId())
	if err != nil {
		return nil, err
	}
	if !thread.TargetLocked {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "the chat has no messages yet; send one before regenerating its title")
	}
	var gen TitleRegenerator
	if s.cfg.Titles != nil {
		gen = s.cfg.Titles()
	}
	if gen == nil && s.cfg.AutoTitles != nil {
		gen = s.cfg.AutoTitles
	}
	if gen == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "automatic titles are not available yet")
	}
	if err := gen.RegenerateTitle(ctx, id.UserID, fromPG(thread.ID)); err != nil {
		var refusal *connect.Error
		if errors.As(err, &refusal) {
			return nil, err
		}
		return nil, connect.NewError(connect.CodeUnavailable, "the title could not be regenerated right now")
	}
	return &harnessv1.RegenerateChatTitleResponse{}, nil
}
