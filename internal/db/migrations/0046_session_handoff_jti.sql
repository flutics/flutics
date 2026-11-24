create table if not exists meadow.session_handoff_jti (
  jti uuid primary key,
  exp timestamptz not null
);
create index if not exists session_handoff_jti_exp_idx on meadow.session_handoff_jti (exp);