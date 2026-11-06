-- Folders, polymorphic app/folder shares and per-user app pins
-- (FOLDERS_DESIGN_REVIEW.md §3). apps.folder_id null = workspace root, so no backfill.
create table meadow.folders (
  id uuid primary key default gen_random_uuid(),
  workspace_id uuid not null references meadow.workspaces(id) on delete cascade,
  parent_id uuid references meadow.folders(id),
  name text not null check (btrim(name) <> ''),
  created_by uuid references meadow.users(id) on delete set null,
  created_at timestamptz not null default now()
);
create unique index folders_parent_name_uq on meadow.folders (workspace_id, parent_id, name) nulls not distinct;
create index folders_parent_idx on meadow.folders (parent_id);

-- Max depth 5 (root = 1) and no cycles. The new parent's ancestor chain is
-- locked first, so concurrent moves serialize (or deadlock and abort) instead
-- of each passing the check and forming a cycle together.
create or replace function meadow.folders_parent_check() returns trigger
  language plpgsql as $$
declare
  anc_depth int := 0;
  has_cycle boolean := false;
  height int;
begin
  if new.parent_id is not null then
    perform 1 from meadow.folders where id = new.parent_id and workspace_id = new.workspace_id;
    if not found then
      raise exception 'parent folder not in this workspace' using errcode = '23514';
    end if;
    perform 1 from meadow.folders where id in (
      with recursive anc(id, parent_id, n) as (
        select f.id, f.parent_id, 1 from meadow.folders f where f.id = new.parent_id
        union all
        select f.id, f.parent_id, anc.n + 1 from meadow.folders f join anc on f.id = anc.parent_id where anc.n < 10
      ) select id from anc) for update;
    with recursive anc(id, parent_id, n) as (
      select f.id, f.parent_id, 1 from meadow.folders f where f.id = new.parent_id
      union all
      select f.id, f.parent_id, anc.n + 1 from meadow.folders f join anc on f.id = anc.parent_id where anc.n < 10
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
    select f.id, sub.lvl + 1 from meadow.folders f join sub on f.parent_id = sub.id where sub.lvl < 10
  )
  select max(lvl) into height from sub;
  if anc_depth + height > 5 then
    raise exception 'folders nest at most 5 levels deep' using errcode = '23514';
  end if;
  return new;
end $$;
create trigger folders_parent_trg
  before insert or update of parent_id on meadow.folders
  for each row execute function meadow.folders_parent_check();

alter table meadow.apps add column if not exists folder_id uuid references meadow.folders(id) on delete set null;
create index if not exists apps_workspace_folder_idx on meadow.apps (workspace_id, folder_id);

create table meadow.shares (
  id uuid primary key default gen_random_uuid(),
  folder_id uuid references meadow.folders(id) on delete cascade,
  app_id uuid references meadow.apps(id) on delete cascade,
  subject_type text not null check (subject_type in ('user','workspace','group','public')),
  subject_id uuid,
  level text check (level in ('operate')),
  created_by uuid references meadow.users(id) on delete set null,
  created_at timestamptz not null default now(),
  check (num_nonnulls(folder_id, app_id) = 1),
  check ((subject_type = 'public') = (subject_id is null)),
  check ((subject_type = 'public') = (level is null))
);
create unique index shares_folder_subject_uq on meadow.shares (folder_id, subject_type, subject_id) where subject_id is not null;
create unique index shares_app_subject_uq on meadow.shares (app_id, subject_type, subject_id) where subject_id is not null;
create unique index shares_folder_public_uq on meadow.shares (folder_id) where subject_type = 'public';
create unique index shares_app_public_uq on meadow.shares (app_id) where subject_type = 'public';
create index shares_app_idx on meadow.shares (app_id);
create index shares_folder_idx on meadow.shares (folder_id);
create index shares_subject_idx on meadow.shares (subject_type, subject_id);

create table meadow.app_pins (
  user_id uuid not null references meadow.users(id) on delete cascade,
  app_id uuid not null references meadow.apps(id) on delete cascade,
  created_at timestamptz not null default now(),
  primary key (user_id, app_id)
);

alter table meadow.workspaces
  add column if not exists sharing_enabled boolean not null default false,
  add column if not exists shares_epoch bigint not null default 1;
