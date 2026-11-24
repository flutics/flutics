-- Same login email may belong to different orgs (cell handoff).
drop index if exists flutics.users_email_uq;
create unique index if not exists users_org_email_uq on flutics.users (org_id, lower(email));