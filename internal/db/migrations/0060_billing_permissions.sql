-- billing:view / billing:manage on built-in Owner and Admin (catalog already in rbac for future use).

insert into flutics.role_permissions (org_id, role_id, permission)
select r.org_id, r.id, p.perm
from flutics.roles r
cross join (values ('billing:view'), ('billing:manage')) as p(perm)
where r.workspace_id is null and lower(r.name) = 'owner'
on conflict do nothing;

insert into flutics.role_permissions (org_id, role_id, permission)
select r.org_id, r.id, 'billing:view'
from flutics.roles r
where r.workspace_id is null and lower(r.name) = 'admin'
on conflict do nothing;