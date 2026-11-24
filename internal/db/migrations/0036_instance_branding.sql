-- Move company branding from workspace JSON to instance_settings; workspace keeps icon + accent only.
with oldest as (
  select id, branding from flutics.workspaces order by created_at asc limit 1
),
brand_count as (
  select count(distinct nullif(trim(branding->>'brand_name'), '')) as n from flutics.workspaces
),
company as (
  select nullif(trim(w.branding->>'brand_name'), '') as name
  from flutics.workspaces w, brand_count bc
  where bc.n = 1 and nullif(trim(w.branding->>'brand_name'), '') is not null
  order by w.created_at asc
  limit 1
)
insert into flutics.instance_settings (key, config, secrets_enc, updated_by, updated_at)
select
  'branding',
  jsonb_strip_nulls(jsonb_build_object(
    'company_name', (select name from company),
    'logo_key', coalesce(
      nullif(trim(o.branding->>'logo_key'), ''),
      nullif(trim(o.branding->>'icon_key'), '')
    ),
    'logo_url', coalesce(
      nullif(trim(o.branding->>'logo_url'), ''),
      nullif(trim(o.branding->>'icon_url'), '')
    ),
    'favicon_key', nullif(trim(o.branding->>'favicon_key'), ''),
    'favicon_url', nullif(trim(o.branding->>'favicon_url'), ''),
    'primary_color', coalesce(nullif(trim(o.branding->>'primary_color'), ''), '#059669'),
    'primary_color_dark', '#34d399'
  )),
  null,
  null,
  now()
from oldest o
where not exists (select 1 from flutics.instance_settings where key = 'branding');

update flutics.workspaces
set branding = jsonb_strip_nulls(jsonb_build_object(
  'accent_color', coalesce(nullif(trim(branding->>'accent_color'), ''), nullif(trim(branding->>'primary_color'), '')),
  'icon_key', coalesce(nullif(trim(branding->>'icon_key'), ''), nullif(trim(branding->>'logo_key'), '')),
  'icon_url', coalesce(nullif(trim(branding->>'icon_url'), ''), nullif(trim(branding->>'logo_url'), ''))
))
where branding != '{}'::jsonb;

-- Drop migrated keys from workspace branding (keep only icon_* and accent_color).
update flutics.workspaces
set branding = jsonb_strip_nulls(jsonb_build_object(
  'accent_color', branding->'accent_color',
  'icon_key', branding->'icon_key',
  'icon_url', branding->'icon_url'
))
where true;
