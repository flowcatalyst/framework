-- The sample items of every client. A list is filtered by client and status and paged by id, so
-- those are indexed columns of their own, never fields of a JSON document. Rows are changed and
-- kept, not appended for ever, so the table is not partitioned.
CREATE TABLE sample_items (
    id         TEXT        NOT NULL PRIMARY KEY,
    client_id  TEXT        NOT NULL,
    version    BIGINT      NOT NULL,
    title      TEXT        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    status     TEXT        NOT NULL CHECK (status IN ('OPEN', 'CLOSED')),
    flagged    BOOLEAN     NOT NULL DEFAULT FALSE,
    opened_at  TIMESTAMPTZ NOT NULL,
    changed_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX sample_items_client_status_id ON sample_items (client_id, status, id);
CREATE INDEX sample_items_client_id ON sample_items (client_id, id);
