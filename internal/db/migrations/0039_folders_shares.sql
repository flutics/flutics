-- Folders, polymorphic app/folder shares and per-user app pins
-- (FOLDERS_DESIGN_REVIEW.md §3). apps.folder_id null = workspace root, so no backfill.
create table flutics.folders (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references flutics.workspaces(id) on delete cascade,
  parent_id uuid references flutics.folders(id),
  name text not null check (btrim(name) <> ''),
  created_by uuid references flutics.users(id) on delete set null,
  created_at timestamptz not null default now()
);
create unique index folders_parent_name_uq on flutics.folders (workspace_id, parent_id, name) nulls not distinct;
create index folders_parent_idx on flutics.folders (parent_id);

-- Max depth 5 (root = 1) and no cycles. The new parent's ancestor chain is
-- locked first, so concurrent moves serialize (or deadlock and abort) instead
-- of each passing the check and forming a cycle together.
create or replace function flutics.folders_parent_check() returns trigger
  language plpgsql as $$
declare
  anc_depth int := 0;
  has_cycle boolean := false;
  height int;
begin
  if new.parent_id is not null then
    perform 1 from flutics.folders where id = new.parent_id and workspace_id = new.workspace_id;
    if not found then
      raise exception 'parent folder not in this workspace' using errcode = '23514';
    end if;
    perform 1 from flutics.folders where id in (
      with recursive anc(id, parent_id, n) as (
        select f.id, f.parent_id, 1 from flutics.folders f where f.id = new.parent_id
        union all
        select f.id, f.parent_id, anc.n + 1 from flutics.folders f join anc on f.id = anc.parent_id where anc.n < 10
      ) select id from anc) for update;
    with recursive anc(id, parent_id, n) as (
      select f.id, f.parent_id, 1 from flutics.folders f where f.id = new.parent_id
      union all
      select f.id, f.parent_id, anc.n + 1 from flutics.folders f join anc on f.id = anc.parent_id where anc.n < 10
    )
    select count(*), coalesce(bool_or(id = new.id), false) into anc_depth, has_cycle from anc;
  end if;
  if has_cycle then
    raise exception 'folder cannot be moved into itself or a subfolder' using errcode = '23514';
  end if;
  -- height of new's subtree including new itself (1 for a leaf or a fresh insert)
  with recursive sub(id, lvl) as (
    select new.id, 1
    union all
    select f.id, sub.lvl + 1 from flutics.folders f join sub on f.parent_id = sub.id where sub.lvl < 10
  )
  select max(lvl) into height from sub;
  if anc_depth + height > 5 then
    raise exception 'folders nest at most 5 levels deep' using errcode = '23514';
  end if;
  return new;
end $$;
create trigger folders_parent_trg
  before insert or update of parent_id on flutics.folders
  for each row execute function flutics.folders_parent_check();

alter table flutics.apps add column if not exists folder_id uuid references flutics.folders(id) on delete set null;
create index if not exists apps_workspace_folder_idx on flutics.apps (workspace_id, folder_id);

create table flutics.shares (
  id uuid primary key default gen_random_uuid(),
  folder_id uuid references flutics.folders(id) on delete cascade,
  app_id uuid references flutics.apps(id) on delete cascade,
  subject_type text not null check (subject_type in ('user','workspace','group','public')),
  subject_id uuid,
  level text check (level in ('operate')),
  created_by uuid references flutics.users(id) on delete set null,
  created_at timestamptz not null default now(),
  check (num_nonnulls(folder_id, app_id) = 1),
  check ((subject_type = 'public') = (subject_id is null)),
  check ((subject_type = 'public') = (level is null))
);
create unique index shares_folder_subject_uq on flutics.shares (folder_id, subject_type, subject_id) where subject_id is not null;
create unique index shares_app_subject_uq on flutics.shares (app_id, subject_type, subject_id) where subject_id is not null;
create unique index shares_folder_public_uq on flutics.shares (folder_id) where subject_type = 'public';
create unique index shares_app_public_uq on flutics.shares (app_id) where subject_type = 'public';
create index shares_app_idx on flutics.shares (app_id);
create index shares_folder_idx on flutics.shares (folder_id);
create index shares_subject_idx on flutics.shares (subject_type, subject_id);

create table flutics.app_pins (
  user_id uuid not null references flutics.users(id) on delete cascade,
  app_id uuid not null references flutics.apps(id) on delete cascade,
  created_at timestamptz not null default now(),
  primary key (user_id, app_id)
);

alter table flutics.workspaces
  add column if not exists sharing_enabled boolean not null default false,
  add column if not exists shares_epoch bigint not null default 1;
