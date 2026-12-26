# The membership site's database

The migrations of `cseed-org/cseed-landing-page`, `backend/migrations/`, copied as they are at commit
`2eaaefa19ca0a962b86dfb1d67c0e97f0cae2e59`. The live database had exactly these tables, indexes and
triggers on 2026-12-25, and Cloudflare's own `d1_migrations`.

The merge tests (`member_merge_site_test.go`) and the browser tests (`web/tests/fake-d1.ts`) run on
them. Don't edit them. When the site gets a new migration, copy it here and change the commit above.
