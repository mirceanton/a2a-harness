-- +goose Up
-- T24: user app credentials. The secret is envelope-encrypted: a random per-record data key (DEK) encrypts the
-- payload, a key-encryption key (KEK, HARNESS_CREDENTIALS_KEY) wraps the DEK, and both bind (owner_id, app_id)
-- as additional authenticated data so a row cannot be swapped onto another user or app. Rows live apart from
-- connected_apps so listing never reads the blobs; ON DELETE CASCADE removes them with their app.
ALTER TABLE connected_apps ADD COLUMN account_name text NOT NULL DEFAULT '';
CREATE TABLE credentials (
    owner_id uuid NOT NULL,
    app_id text NOT NULL,
    kek_id text NOT NULL,
    wrapped_dek bytea NOT NULL,
    ciphertext bytea NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, app_id),
    FOREIGN KEY (owner_id, app_id) REFERENCES connected_apps(owner_id, app_id) ON DELETE CASCADE
);
-- The re-wrap job after a KEK rotation finds rows still wrapped by an old key.
CREATE INDEX credentials_kek_idx ON credentials(kek_id);

-- +goose Down
DROP TABLE credentials;
ALTER TABLE connected_apps DROP COLUMN account_name;
