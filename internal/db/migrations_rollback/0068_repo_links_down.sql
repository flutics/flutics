drop index if exists flutics.deploys_queued_idx;
drop index if exists flutics.deploys_link_idx;
alter table flutics.deploys drop column if exists link_id;
alter table flutics.deploys drop column if exists attempts;
alter table flutics.deploys drop column if exists next_attempt_at;
alter table flutics.deploys drop column if exists error;
drop table if exists flutics.repo_links;
