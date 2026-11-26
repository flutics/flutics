-- One-time backfill from role_bindings into access_grants (idempotent).

insert into flutics.access_grants (org_id, scope_type, scope_id, subject_type, subject_id, role_id)
select
  rb.org_id,
  'workspace',
  rb.workspace_id,
  case
    when rb.subject_type = 'user' then 'user'
    when og.id is not null then 'org_group'
    else 'group'
  end,
  case
    when rb.subject_type = 'user' then rb.subject_id
    when og.id is not null then og.id
    else rb.subject_id
  end,
  rb.role_id
from flutics.role_bindings rb
left join lateral (
  select og.id
  from flutics.groups g
  join flutics.org_groups og
    on og.org_id = g.org_id
   and og.source = g.source
   and coalesce(og.external_id, '') = coalesce(nullif(trim(g.external_id), ''), '')
   and og.slug = case
         when nullif(trim(g.external_id), '') is not null then
           lower(regexp_replace(regexp_replace(trim(g.external_id), '[^a-zA-Z0-9]+', '-', 'g'), '(^-+|-+$)', '', 'g'))
         else g.slug
       end
  where rb.subject_type = 'group' and g.id = rb.subject_id and g.org_id = rb.org_id
  limit 1
) og on true
on conflict do nothing;