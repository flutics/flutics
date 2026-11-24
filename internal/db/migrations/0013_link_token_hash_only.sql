-- Plaintext link tokens are never stored in the database session.
drop function if exists flutics_rt.link_token();
