-- Cap individual blob size (bundles and staged uploads) so runaway writes cannot exhaust the database.
alter table meadow.blobs
  add constraint blobs_data_size check (octet_length(data) <= 67108864);
