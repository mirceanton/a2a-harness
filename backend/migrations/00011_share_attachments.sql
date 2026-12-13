-- +goose Up
-- A download is authorized by membership in one specific active snapshot.
CREATE TABLE share_attachments (
    share_id uuid NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    attachment_id uuid NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    PRIMARY KEY (share_id, attachment_id)
);
CREATE INDEX share_attachments_attachment_idx ON share_attachments(attachment_id);

-- +goose Down
DROP TABLE share_attachments;
