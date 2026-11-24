create table flutics.workspace_email_settings (
  workspace_id uuid primary key references flutics.workspaces(id) on delete cascade,
  enabled boolean not null default true,
  use_instance_smtp boolean not null default true,
  smtp jsonb not null default '{}',
  from_address text not null default '',
  from_name text not null default '',
  allowed_from text[] not null default '{}',
  max_per_minute int not null default 60,
  max_per_day int not null default 2000,
  updated_by uuid references flutics.users(id) on delete set null,
  updated_at timestamptz not null default now()
);

create table flutics.email_outbox (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  app_id uuid references flutics.apps(id) on delete set null,
  app_slug text not null default '',
  action_id text not null default '',
  step int not null default 0,
  correlation_id text not null default '',
  idempotency_key text not null,
  status text not null default 'queued' check (status in ('queued','sending','sent','failed','canceled')),
  attempts int not null default 0,
  next_attempt_at timestamptz not null default now(),
  locked_until timestamptz,
  locked_by text,
  last_error text,
  from_addr text not null,
  reply_to text,
  to_addrs text[] not null,
  cc_addrs text[] not null default '{}',
  bcc_addrs text[] not null default '{}',
  subject text not null,
  text_body text,
  html_body text,
  attachments jsonb not null default '[]',
  message_id text not null,
  smtp_response text,
  sent_at timestamptz,
  created_by uuid references flutics.users(id) on delete set null,
  created_at timestamptz not null default now(),
  unique (workspace_id, idempotency_key)
);
create index email_outbox_due on flutics.email_outbox (next_attempt_at) where status in ('queued','sending');
create index email_outbox_ws on flutics.email_outbox (workspace_id, created_at desc);
