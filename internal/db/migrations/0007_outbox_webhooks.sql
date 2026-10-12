-- Dead-letter flag for exhausted outbox deliveries (webhooks and other handlers).

alter table meadow.event_outbox add column if not exists dead_letter boolean not null default false;
