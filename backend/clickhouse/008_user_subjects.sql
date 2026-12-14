CREATE TABLE IF NOT EXISTS harness_usage.user_subjects
(
    subject String,
    owner UUID,
    updated_at DateTime64(9, 'UTC')
)
ENGINE = ReplacingMergeTree(updated_at)
ORDER BY subject
