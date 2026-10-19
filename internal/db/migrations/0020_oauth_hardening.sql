alter table meadow.oauth_authorization_codes
  add column if not exists family_id uuid;
