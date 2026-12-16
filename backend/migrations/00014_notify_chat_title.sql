-- +goose Up
-- A title is mutable metadata, not transcript content. Wake active viewers
-- without retaining previous titles in chat events or shared snapshots.
-- +goose StatementBegin
CREATE FUNCTION notify_chat_title() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('harness_chat_events', 'title:' || NEW.id::text);
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER chat_title_changed AFTER UPDATE OF title ON threads
    FOR EACH ROW WHEN (OLD.title IS DISTINCT FROM NEW.title)
    EXECUTE FUNCTION notify_chat_title();

-- +goose Down
DROP TRIGGER chat_title_changed ON threads;
DROP FUNCTION notify_chat_title();
