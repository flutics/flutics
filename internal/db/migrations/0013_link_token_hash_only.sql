-- Plaintext link tokens are never stored in the database session.
drop function if exists meadow_rt.link_token();
