# What setup has and has not been tested against

`scripts/setup` changes three things a club cannot easily undo: its Cloudflare
account, its Discord application's records, and the files on its host. This page
says plainly how far each part has been tested, so you can decide how much to trust
it, and what to check by hand.

**In short: the Cloudflare and Discord steps have so far run only against
simulations of Cloudflare and Discord, never against a real account.** The host
steps have run in tests on Linux, in Docker, with the real file owners and modes; `export` and
`import` only with Docker simulated.
The list of what still has to be tried on a real account is
[Real-world tests](real-world-tests.md).

## How each part has been tested

| Part | Tested against | Not yet tried |
| --- | --- | --- |
| `scripts/setup check`, `host`, `install-units` | Unit tests, and file writes with real owners and modes as root in Docker | A real host end to end, rootless Docker, SELinux enforcing |
| `scripts/setup preview` | A simulated Cloudflare API whose answers were copied from a real account during a read-only check, and recorded outputs (goldens) | A run on each club's account. It only reads, so it is the safe first step |
| `scripts/setup apply` (tunnel, DNS, Access, rules, backup database and Worker) | A simulated Cloudflare API that keeps state between calls, and tests that each write happens in the safe order and that nothing is deleted | **Every create call.** None has been sent to real Cloudflare. Request bodies come from Cloudflare's API reference |
| `scripts/setup discord` and `discord connect` | A simulated Discord API, and a real terminal for the questions | **Every call to real Discord**, including whether one approval returns both your account and the webhook |
| `scripts/setup kit` | Unit tests, a real terminal (pseudo-terminal), and the real `age` command-line tool | Pasting the key from real terminals (Windows Terminal, PuTTY, macOS Terminal) over SSH |
| `scripts/setup verify` | A simulated dashboard behind simulated Access, a simulated backup Worker and a simulated Discord | Real Cloudflare Access in front of a real dashboard and Worker |
| The setup page's install steps (`/setup`) | Tests of the server and of the page in a browser | A real backup service writing its status note |
| `scripts/setup export` and `import` | Unit tests of the bundle (round trip, wrong passphrase, tampering, every path and mode rule), launcher tests with Docker faked; the review of #131 also ran the move runbook's commands in BusyBox and on a real systemd | A real `docker run` with the real image, and a move between two real hosts |
| The access sync (`dashboard access-sync`, the Officers page card) | A simulated Cloudflare Access API that keeps state, including refusals, surprises and a restored database | **Every call to real Cloudflare**: writing the group, reading it back, ending sessions, and which token permission each needs |
| The access sync's state on the setup page and in `verify` | Unit tests of the summary, and a read-only status command against a test database | A real dashboard with the sync turned on |

## What this means for you

- **Run `scripts/setup preview` first.** It only reads. Read every line before you
  apply anything.
- **Try a test install before the real one.** Use a spare hostname under your
  domain and `--name-prefix`, as [Real-world tests](real-world-tests.md) section 0
  describes, so the real install is not touched.
- **Setup never deletes and never changes what exists.** If a real Cloudflare
  answer differs from the simulation, the tool is built to stop, write nothing
  further, and print what to do. That is a design promise checked against the
  simulation, not yet against Cloudflare.
- **Check two things by hand after apply**, because setup cannot read them back:
  the cache rule must say **Bypass cache**, and Bot Fight Mode must be **Off**.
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
  has signed in; the setup page can.

This page changes as the real-world tests pass. Until a line there is marked
passed, treat that part as untested on real accounts.
