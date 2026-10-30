-- Move company branding from workspace JSON to instance_settings; workspace keeps icon + accent only.
insert into meadow.instance_settings (key, config, secrets_enc, updated_by, updated_at)
select
  'branding',
  case
    when (select count(distinct nullif(trim(branding->>'brand_name'), '')) from meadow.workspaces) = 1 then (
      select jsonb_strip_nulls(jsonb_build_object(
        'company_name', nullif(trim(w.branding->>'brand_name'), ''),
        'logo_key', w.branding->>'logo_key',
        'logo_url', w.branding->>'logo_url',
        'favicon_key', w.branding->>'favicon_key',
        'favicon_url', w.branding->>'favicon_url',
        'primary_color', coalesce(nullif(trim(w.branding->>'primary_color'), ''), '#059669'),
        'primary_color_dark', '#34d399'
      ))
      from meadow.workspaces w
      where nullif(trim(w.branding->>'brand_name'), '') is not null
      order by w.created_at asc
      limit 1
    )
    else jsonb_build_object(
      'primary_color', '#059669',
      'primary_color_dark', '#34d399'
    )
  end,
  null,
  null,
  now()
where not exists (select 1 from meadow.instance_settings where key = 'branding');

update meadow.workspaces
set branding = jsonb_strip_nulls(jsonb_build_object(
  'accent_color', coalesce(nullif(trim(branding->>'accent_color'), ''), nullif(trim(branding->>'primary_color'), '')),
  'icon_key', branding->>'icon_key',
  'icon_url', coalesce(nullif(trim(branding->>'icon_url'), ''), branding->>'logo_url'),
  'logo_key', branding->>'logo_key'
))
where branding != '{}'::jsonb;

-- Drop migrated keys from workspace branding (keep only icon_* and accent_color).
update meadow.workspaces
set branding = jsonb_strip_nulls(jsonb_build_object(
  'accent_color', branding->'accent_color',
  'icon_key', coalesce(branding->>'icon_key', branding->>'logo_key'),
  'icon_url', branding->'icon_url'
))
where true;
