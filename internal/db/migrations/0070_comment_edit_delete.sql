-- Authors edit and soft-delete their own comments.
alter table flutics.record_comments add column edited_at timestamptz, add column deleted_at timestamptz;
