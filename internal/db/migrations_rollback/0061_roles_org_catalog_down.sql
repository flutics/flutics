alter table flutics.roles drop constraint if exists roles_custom_workspace_null;

update flutics.roles r
set workspace_id = l.former_workspace_id
from flutics.role_workspace_catalog_legacy l
where r.id = l.role_id;

drop table if exists flutics.role_workspace_catalog_legacy;