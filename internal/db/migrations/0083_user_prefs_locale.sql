-- Preferred UI locale; empty follows the browser/OS Accept-Language.
alter table flutics.user_prefs add column locale text not null default ''
  check (locale in ('', 'en', 'pt-BR'));
