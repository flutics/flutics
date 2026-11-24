create table flutics.quotas (
  scope text not null check (scope in ('platform', 'workspace', 'app', 'user')),
  scope_id text not null default '',
  metric text not null,
  limit_value bigint not null check (limit_value >= 0),
  primary key (scope, scope_id, metric)
);

create table flutics.usage_counters (
  scope text not null,
  scope_id text not null default '',
  metric text not null,
  period text not null default '',
  value bigint not null default 0,
  primary key (scope, scope_id, metric, period)
);

create index usage_counters_metric_period on flutics.usage_counters (metric, period);
