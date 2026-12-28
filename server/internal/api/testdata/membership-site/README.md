# The membership site's database

The migrations of `cseed-org/cseed-landing-page`, `backend/migrations/`, copied as they are at commit
`58f8429b1ad46d24bd8f1f2ed610183a714403ec`. With the first six, the live database had exactly these tables,
indexes and triggers on 2026-12-25, and Cloudflare's own `d1_migrations`.

The merge tests (`member_merge_site_test.go`) and the browser tests (`web/tests/fake-d1.ts`) run on
them. Don't edit them. When the site gets a new migration, copy it here and change the commit above.
