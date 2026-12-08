-- +goose Up
-- +goose StatementBegin
-- project ids are now "project-" + a UUID (44 chars); old rows keep their plain UUID ids
ALTER TABLE projects MODIFY id VARCHAR(64) NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- fails if a "project-" id exists: delete or rename those rows first
ALTER TABLE projects MODIFY id VARCHAR(36) NOT NULL;
-- +goose StatementEnd
