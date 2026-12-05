# What setup has and has not been tested against

`scripts/setup` changes three things a club cannot easily undo: its Cloudflare
account, its Discord application's records, and the files on its host. This page
says plainly how far each part has been tested, so you can decide how much to trust
it, and what to check by hand.

**In short: the whole fresh-install route has run once on real accounts** (real
Cloudflare, Discord and GitHub, on a Raspberry Pi, November 2026), from `check` to
`verify`, and worked, with one false alarm in `verify`. One successful run on one
account is not proof for every account. What has still run only against
simulations: `export` and `import`, the access sync, a non-empty account with
`--name-prefix`, and every failure path. The run's findings are in the run log at
the top of [Real-world tests](real-world-tests.md), with the list of what is left.

## How each part has been tested

| Part | Tested against | Not yet tried |
| --- | --- | --- |
| `scripts/setup check`, `host`, `install-units` | Unit tests, and file writes with real owners and modes as root in Docker | Rootless Docker, SELinux enforcing. A real host end to end passed once (Raspberry Pi, Debian 13) |
| `scripts/setup preview` | A simulated Cloudflare API whose answers were copied from a real account during a read-only check, and recorded outputs (goldens) | A run on each club's account. It only reads, so it is the safe first step. One real account passed |
| `scripts/setup apply` (tunnel, DNS, Access, rules, backup database and Worker) | A simulated Cloudflare API that keeps state between calls, and tests that each write happens in the safe order and that nothing is deleted | One real run created everything on an account that already had a tunnel, route, DNS record and backup Access application. Not tried: a completely empty account, `--name-prefix`, a refused request midway, the two opt-in flags |
| `scripts/setup discord` and `discord connect` | A simulated Discord API, and a real terminal for the questions | One real run of each passed. Not tried: a refused secret, an expired link |
| `scripts/setup kit` | Unit tests, a real terminal (pseudo-terminal), and the real `age` command-line tool | One real run passed (key made on the host). Not tried: other terminals (Windows Terminal, PuTTY, macOS Terminal), the `--age-recipient` way |
| `scripts/setup verify` | A simulated dashboard behind simulated Access, a simulated backup Worker and a simulated Discord | Two real runs (25 of 26, then 27 of 28 checks right). The one wrong check, a false problem on the backup store because real Access answers a JSON request with JSON, is fixed in #160 and not yet rerun on a real host |
| The install steps in Settings → Advanced (`/settings#install-steps`) | Tests of the server and of the page in a browser | A real backup service writing its status note |
| `scripts/setup export` and `import` | Unit tests of the bundle (round trip, wrong passphrase, tampering, every path and mode rule), launcher tests with Docker faked; the review of #131 also ran the move runbook's commands in BusyBox and on a real systemd | A real `docker run` with the real image, and a move between two real hosts |
| The access sync (`dashboard access-sync`, the Cloudflare access panel in Settings → Advanced → Cloudflare connectors) | A simulated Cloudflare Access API that keeps state, including refusals, surprises and a restored database | **Every call to real Cloudflare**: writing the group, reading it back, ending sessions, and which token permission each needs |
| `scripts/setup apply` for the sign-in sync (the dashboard's own Access group, that group added to the Officer Dashboard allow policy, the sync's token file, the six Access settings in `dashboard.env`) | The simulated Cloudflare API, on a new account and on a finished install; tests that a second run sends nothing, that no setting is left partial, that the token is never printed and that a policy other applications share is not edited | **Everything on real Cloudflare**: creating a group with the placeholder address, updating an existing policy, and a dashboard running with Access verification turned on. The list is in [Real-world tests, section 6](real-world-tests.md#6-access-email-and-access-sync-130-and-132-merged) |
| The access sync's state in Settings → Advanced and in `verify` | Unit tests of the summary, and a read-only status command against a test database | A real dashboard with the sync turned on |

## What this means for you

- **Run `scripts/setup preview` first.** It only reads. Read every line before you
  apply anything.
- **Try a test install before the real one.** Use a spare hostname under your
  domain and `--name-prefix`, as [Real-world tests](real-world-tests.md) section 0
  describes, so the real install is not touched.
- **Setup never deletes and never changes what exists.** If a real Cloudflare
  answer differs from the simulation, the tool is built to stop, write nothing
  further, and print what to do. That is a design promise checked against the
  simulation; the one real run met no such difference.
- **Check two things by hand after apply**, because setup cannot read them back:
  the cache rule must say **Bypass cache** (it did on the real run), and Bot Fight
  Mode must be **Off** unless you keep it on knowingly.
- **The manual steps stay the reference.** [Cloudflare setup](cloudflare.md) and the
  [manual steps of Fresh install](fresh-install.md#the-manual-steps-reference-and-fallback)
  describe the same result by hand. If setup stops in a way you do not understand,
  finish that part by hand and run setup again: it adopts what you made.
- **Report what you find.** When you work through the real-world list, mark each
  line, and write down what the tool printed for anything that failed.

## Known limits

- **`verify` checks that Access is in front, not whose Access it is.** It accepts a
  redirect to any team's Access sign-in, and does not compare the team or the
  application with this install's. A hostname behind another team's Access would
  pass; this is rare, because the hostname is the install's own.
- **`verify` cannot see the database**, so it cannot tell whether the first owner
  has signed in; Settings → Advanced can.

This page changes as the real-world tests pass. Until a line there is marked
passed, treat that part as untested on real accounts.
