-- DS-5: org-wide teams as share subjects (flutics.org_groups).
alter table flutics.shares drop constraint if exists shares_subject_type_check;
alter table flutics.shares add constraint shares_subject_type_check
  check (subject_type in ('user', 'workspace', 'group', 'public', 'team'));