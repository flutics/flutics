-- How @mentions reach a user: in_app (inbox), email (inbox and mail) or off.
alter table flutics.user_prefs add column notify_mentions text not null default 'in_app'
  check (notify_mentions in ('in_app', 'email', 'off'));
