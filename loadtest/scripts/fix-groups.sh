#!/usr/bin/env bash
# Repair workspace RBAC groups (avoid clashing with the $GROUPS env var from publish_order.py).
set -euo pipefail
# PSQL: the psql command for the load-test database, set by provision.sh.
: "${PSQL:?run this through provision.sh}"
LOAD_GROUPS=(ops-admin sales sales-manager finance warehouse purchasing production shipping exec marketing legal people purchasing-lead)
for oid_slug in org1 org2 org3 org4 org5; do
  ws=$($PSQL -tA -c "select w.id::text from flutics.workspaces w join flutics.orgs o on o.id=w.org_id where o.slug='$oid_slug' and w.slug='default'")
  oid=$($PSQL -tA -c "select id::text from flutics.orgs where slug='$oid_slug'")
  $PSQL -c "delete from flutics.group_members gm using flutics.groups g where g.id=gm.group_id and g.workspace_id='$ws'::uuid" >/dev/null
  $PSQL -c "delete from flutics.groups where workspace_id='$ws'::uuid" >/dev/null
  for g in "${LOAD_GROUPS[@]}"; do
    $PSQL -c "insert into flutics.groups(workspace_id,org_id,name,slug) values ('$ws'::uuid,'$oid'::uuid,'$g','$g')" >/dev/null
  done
  admin=$($PSQL -tA -c "select id::text from flutics.users where email='${oid_slug}-admin@load.test'")
  $PSQL -c "insert into flutics.group_members(group_id,user_id,org_id) select g.id,'$admin'::uuid,g.org_id from flutics.groups g where g.workspace_id='$ws'::uuid" >/dev/null
  for u in 1 2 3 4; do
    uid=$($PSQL -tA -c "select id::text from flutics.users where email='${oid_slug}-user${u}@load.test'")
    $PSQL -c "insert into flutics.group_members(group_id,user_id,org_id) select g.id,'$uid'::uuid,g.org_id from flutics.groups g where g.workspace_id='$ws'::uuid and g.slug in ('sales','warehouse','finance')" >/dev/null
  done
  member_role=$($PSQL -tA -c "select id::text from flutics.roles where workspace_id is null and org_id='$oid'::uuid and name='Member' limit 1")
  $PSQL -c "insert into flutics.role_bindings(workspace_id,role_id,subject_type,subject_id,org_id)
    select '$ws'::uuid,'$member_role'::uuid,'group',g.id,g.org_id from flutics.groups g
    where g.workspace_id='$ws'::uuid and g.slug in ('sales','warehouse','finance','ops-admin')
    on conflict do nothing" >/dev/null
  echo "groups ok $oid_slug"
done
