-- Google directory sync: track suspensions driven by directory sync vs admin action.
alter table flutics.users add column if not exists directory_suspended boolean not null default false;
