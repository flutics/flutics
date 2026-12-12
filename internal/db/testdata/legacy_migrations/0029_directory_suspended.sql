-- Google directory sync: track suspensions driven by directory sync vs admin action.
alter table meadow.users add column if not exists directory_suspended boolean not null default false;
