-- Split legacy rows that stored several domains in one text value (newlines, commas, or spaces).
with bad as (
  select workspace_id, domain
  from flutics.workspace_sso_domains
  where domain ~ E'[\\s,@]'
),
parts as (
  select b.workspace_id, trim(both from part) as domain
  from bad b,
       regexp_split_to_table(
         regexp_replace(lower(trim(b.domain)), '^@+', ''),
         E'[\\s,]+'
       ) as part
),
deleted as (
  delete from flutics.workspace_sso_domains d
  using bad b
  where d.workspace_id = b.workspace_id and d.domain = b.domain
  returning 1
)
insert into flutics.workspace_sso_domains (domain, workspace_id)
select p.domain, p.workspace_id
from parts p
where p.domain <> ''
on conflict (domain) do nothing;
