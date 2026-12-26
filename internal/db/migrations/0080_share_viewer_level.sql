-- Phase 1 cross-workspace shares are Viewer (read-only queries), not operate.
alter table flutics.shares drop constraint if exists shares_level_check;
update flutics.shares set level = 'viewer' where level = 'operate';
alter table flutics.shares add constraint shares_level_check check (level in ('viewer'));