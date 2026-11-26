-- Data backfill is not reversed; drop only rows that mirror current role_bindings.
delete from flutics.access_grants ag
using flutics.role_bindings rb
where ag.org_id = rb.org_id
  and ag.scope_type = 'workspace'
  and ag.scope_id = rb.workspace_id
  and ag.role_id = rb.role_id
  and (
    (ag.subject_type = 'user' and rb.subject_type = 'user' and ag.subject_id = rb.subject_id) or
    (ag.subject_type = 'group' and rb.subject_type = 'group' and ag.subject_id = rb.subject_id)
  );