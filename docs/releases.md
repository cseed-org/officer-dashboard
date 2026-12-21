# Releases and dependency updates

Every push to `main` runs the pinned release-please CLI with a GitHub App
token, using the root `release-please-config.json` and `.release-please-manifest.json`. It maintains one
release PR containing `CHANGELOG.md`, `version.txt`, the release manifest, and both
Node package versions and lockfiles. Only `feat`,
`fix`, `perf` and `deps` commits propose a release or appear in its notes;
`deps-dev`, `docs`, `chore`, `ci`, `build`, `test`, `refactor`, `style`
and `revert` changes stay hidden and never cut a release on their own. A gate
(`scripts/release-gate.mjs`) enforces this strictly: the workflow skips the
release-pr step unless a commit since the last `vX.Y.Z` tag has one of the four
types, so a breaking marker or `BREAKING CHANGE` note on a hidden type (such as
`ci!: replace the build environment`) cannot open a release PR.

Review the proposed version and notes, wait for all required checks, then squash
merge the release PR with its generated `chore(main): release ...` title. Release
PRs require a person to merge them.

Release-please creates the immutable `vX.Y.Z` tag and GitHub Release. The release
image workflow waits up to 75 minutes — beyond main CI's worst-case critical path
of about 60 minutes — for that commit's successful main CI run and `publish` job,
retrying transient GitHub API errors, then promotes the image digest that exact
run attempt recorded as a CI artifact to semantic version tags.
It does not build another image and never resolves the mutable sha-commit
source tag. Failed or missing publication stops promotion;
the GitHub Release may exist before image aliases or the attestation are ready. A
timeout while main CI is still running is routine, not an incident: reruns are
idempotent, so rerun the failed release-image workflow
from Actions once CI is green; keep the original release/tag. A rerun uses the
workflow file of its release's tag. If that file has no `queue: max` (`v1.1.1` and
older), a waiting run can be replaced by the next one: before rerunning such a
release, check that **Actions > Publish release image** shows no waiting or running
run. See
[image tags and verification](deployment.md#release-images-and-verification).

## Before releasing member removal

Once, before the first release with **Remove** and **Delete** on the Members page. The real
Cloudflare D1 schema isn't in this repository, so someone with access to the `cseed-membership`
database reads it. This query only reads, and returns no member data:

```sql
SELECT type, name, tbl_name, sql FROM sqlite_master;
```

Check each of these, and don't release until it is settled:

1. **Tables linked to `People`.** The dashboard finds every other table with a plain foreign key
   to `People(person_id)` by itself. **Remove** deletes the member's rows there in the same batch,
   **Undo** puts them back and **Delete** erases the copy. Read each such table: is every row that
   names a member really *theirs*, and fine to delete with them? A table that only mentions a
   member, such as who approved something, must not have this foreign key.

   It refuses every Remove and Delete, and names the table, when:

   - the foreign key has `ON DELETE CASCADE`, `SET NULL` or `SET DEFAULT`;
   - the table points at members in more than one column, or by anything but `person_id`;
   - the table has no primary key;
   - yet another table has a foreign key to it, or to `Membership_submissions`.
2. **Records that point at another record.** When a column of `People` has a foreign key to
   `People`, such as a mark for duplicates, a member whom others point at can't be removed before
   those are. The refusal counts and names them. Undo refuses while the record this one points at
   is gone, so that one has to come back first. For the same reason Delete refuses, and names them,
   while the saved copy of another removed member points at this one: undo or delete those first.
3. **Triggers on `People`, `Membership_submissions` and the tables in step 1.** The dashboard
   allows:

   - one on `UPDATE`, because Remove, Undo and Delete never send one;
   - one on `INSERT` that only checks, such as a check of an email's domain;
   - one on `INSERT` or `DELETE` that only counts: nothing but `UPDATE other_table SET …` with that
     table's own columns, numbers and texts, no `WHEN`, and nothing from `OLD` or `NEW`. The other
     table can't hold members' rows (step 1) or have triggers of its own.

   It refuses Remove and Delete, and names the trigger, for anything else, and for one whose text it
   can't read for certain, such as one with a comment, a function or a subquery. Read each refused
   one: does it stop a delete, change other rows, or copy a deleted row to another table? A copy
   means Delete wouldn't erase them. Changing the rule means changing `harmlessTrigger` in
   `server/internal/cloudflare/structure.go`.

   For each check on `INSERT`, count the records it would refuse today. They were added before
   the check or changed since, and **Undo could never put them back**: the copy stays, but D1
   refuses it. Remove doesn't warn about them. Use the check's whole `WHEN`, exactly as the first
   query returned it, with every `NEW.` taken out. Don't shorten it to one column or to the ending:
   a check can cover both email columns, and more than the domain, such as a missing name or a
   space. For a made-up check on both:

   ```sql
   -- WHEN (NEW.uw_email IS NOT NULL AND (NEW.uw_email NOT LIKE '_%@uw.edu' OR instr(NEW.uw_email, ' ') > 0))
   --   OR (NEW.cs_email IS NOT NULL AND (NEW.cs_email NOT LIKE '_%@cs.example' OR instr(NEW.cs_email, ' ') > 0))
   SELECT count(*) FROM People
   WHERE (uw_email IS NOT NULL AND (uw_email NOT LIKE '_%@uw.edu' OR instr(uw_email, ' ') > 0))
      OR (cs_email IS NOT NULL AND (cs_email NOT LIKE '_%@cs.example' OR instr(cs_email, ' ') > 0));
   ```

   Run one count for each check. If a count isn't 0, settle those records or the check before the release.
4. **Other tables about the same people.** Look for tables with a person ID, name or email and
   no foreign key. Delete leaves their rows, so someone has to decide what happens to them.
5. **Columns.** None of these tables has a generated column. The dashboard refuses Remove if the
   member has rows in one that does.

The structure can be tried out before the release. Save the answer of the first query, as the D1 API
gives it on one line, in `.pane/prompts/d1-structure.txt`, which git must ignore because this
repository is public. Then `go test ./internal/api -run TestMemberRemoveOnTheRealStructure` removes,
restores and deletes a made-up member in a local copy of it. Without the file that test is skipped.

Then check that the real D1 API answers the two reads the dashboard makes before every removal.
If it refuses either, Remove refuses everyone:

```sql
PRAGMA table_xinfo("People");
PRAGMA foreign_key_list("Membership_submissions");
```

## What a release carries

A published release has three parts, none built by hand:

| Part | Where | Made by |
| --- | --- | --- |
| Notes and the `vX.Y.Z` tag | the GitHub Release | release-please, when a person merges the release PR |
| App image `ghcr.io/cseed-org/officer-dashboard:X.Y.Z` | GHCR | `release-publish.yml`, promoting the digest main CI built |
| Release package `officer-dashboard-X.Y.Z.tar.gz`, `.zip` and `SHA256SUMS` | release assets, linked from a **Downloads** section in the notes | `release-package.yml` |

The package is the tagged source: app, scripts, tests and every Markdown doc. It
leaves out the screenshots (`docs/evidence` and the images under `web/design`),
which are most of the repository's size; the images the app serves
(`web/public`) stay. In the packaged docs, links into `docs/evidence` point at
GitHub at the release tag, so they still open. It holds no binary and no image
tarball: the app image stays on GHCR.

The exclusion list is the `export-ignore` lines in `.gitattributes`, and nowhere
else: `scripts/release-package.mjs` packages what `git archive` exports. It then
refuses to continue if an image sits outside `web/public` or the package passes
15 MB, so a new screenshot folder fails the packaging run instead of quietly
growing the download. Fix that by adding an `export-ignore` line.

GitHub's own **Source code** links follow the same `export-ignore` lines, so they
are slim for every tag made after those lines reached `main`. They cannot rewrite
links: the docs that link into `docs/evidence` have dead relative links there.
`v0.15.0`'s Source code archives stay large, because GitHub builds them from that
commit. Point people at the Downloads section.

A package has no git history. Updating the app is unaffected (the updater pulls
images), but refreshing the installed scripts and Compose files means downloading
the newer package; see
[Fresh install](deploy/fresh-install.md#install-from-a-release-package-instead-of-git-clone).

### Verify a download

The tag of a published release can't move, but its files can be replaced: GitHub's
immutable releases are off, because packaging attaches the files after publication
and a rerun replaces them. So verify a download by its build provenance, which shows
that this repository's packaging workflow built it:

```sh
gh attestation verify officer-dashboard-X.Y.Z.tar.gz --repo cseed-org/officer-dashboard \
  --signer-workflow cseed-org/officer-dashboard/.github/workflows/release-package.yml
```

`sha256sum -c SHA256SUMS --ignore-missing` only finds a damaged download, because
`SHA256SUMS` can be replaced along with the files. Adding
`--source-ref refs/tags/vX.Y.Z` to the first command also proves which tag the
workflow ran from, not which version the file holds.

### Rerun or backfill a package

Packaging runs on its own when a release is published, and never blocks image
promotion. To rerun it, or to package a release published before this workflow
existed, open **Actions > Attach release package > Run workflow** and enter the
tag (`vX.Y.Z`), or run `gh workflow run release-package.yml -f tag=vX.Y.Z`.
A rerun replaces the three assets and the Downloads section; it never creates,
retags or deletes a release. The script and `.gitattributes` always come from
`main`, so an older tag is packaged by today's rules. Rebuilt archives hold the
same files, but their bytes, and so their checksums and attestations, can differ
from the earlier run's.

To try it locally without touching GitHub:

```sh
node scripts/release-package.mjs build --ref HEAD --out /tmp/package --snapshot
```

## How the number is chosen

Nobody types a version number; [1.0.0](#why-100-follows-0241) is the exception.
Release-please reads the commit titles merged since the last release and proposes
the next one in the release PR:

| Merged since the last release | Next number |
| --- | --- |
| only `fix`, `perf` or `deps` | the patch goes up: `0.15.0` to `0.15.1` |
| at least one `feat` | the minor goes up: `0.15.0` to `0.16.0` |
| only `docs`, `ci`, `chore`, `test` and the other hidden types | no release and no new number |

It writes that number to `version.txt`, `.release-please-manifest.json`, both
`package.json` files and both lockfiles. Merging the release PR is the one manual
step, and it publishes the tag and release with that number.

The packaging run then checks the number before attaching anything: the tag must
equal `v` + `version.txt` at the tagged commit, both `package.json` files must
carry the same version, and it must be greater than every other published stable
release. A manual run skips only the last check, so an older release can be
backfilled. The package file names, the Downloads section and the image tag all
carry that number. `dashboard version` inside the image prints the commit
instead, because the release image is the one CI already built, promoted without
a rebuild.

Dependabot looks for new versions weekly and proposes one only when it has been out
for seven days, so one that is withdrawn within days never arrives; security updates
don't wait. `registry:3` and the Python test image, both pinned by digest and used only in
CI, get no proposals: refresh them by hand. Dependabot uses `deps:` / `deps-dev:` titles. The auto-merge workflow runs only
when both the PR author and the event actor are `dependabot[bot]`, parses the
structured `updated-dependencies` YAML trailer in Dependabot's own commit
metadata (grouped updates included), and fails closed: every listed dependency
must carry a recognized semver update type or the PR stays manual. Minor and
patch PRs are queued into GitHub's auto-merge queue only if the head is still
the inspected commit at that moment; they still need every required check and
any required approval to pass. That check happens once, when the merge is
queued. A later push by Dependabot runs the workflow again, and if the update
no longer qualifies or can't be read, the workflow withdraws the merge it
queued, never one a person queued (unless they queue it at that very moment). A later push by
someone with write access (pressing **Update branch**, for example) is not
inspected and does not withdraw the queued merge: the PR merges with that
commit once the checks pass. Pushing to a queued Dependabot branch is
therefore approving what you pushed. GitHub Actions updates (branches under
`dependabot/github_actions/`) and updates of the release-please CLI (in
`.github/release-please`) are never queued, because they run inside the
workflows and no pull request check tries the CLI: a person reviews and merges
them. Playwright gets a PR of its own, because a person has to move the image in
`compose.dev.yaml` with it. Compose image updates (branches under
`dependabot/docker_compose/`) are never queued either: a person reviews and merges
them. Updates recognized as major
receive the `major-update` label — created on the fly if missing — and require
manual review and merging. PRs with missing, incomplete or unrecognized metadata
wait for a person too; the workflow adds no `major-update` label to them. Docker updates are often among them:
Dependabot gives no update type for a new digest or for a tag such as
`26-bookworm-slim`. A tag with a full version, such as `1.27.5-bookworm`, can have
one, and then follows the same rules as any other update. Node upgrades stay on LTS majors; odd-numbered Node majors are excluded from automatic dependency updates.

The workflow queues auto-merge with the release App's token, not the default
`GITHUB_TOKEN`. GitHub records whoever queued auto-merge as the merger, and it
starts no workflow for a push made by `github-actions[bot]`: a Dependabot PR
queued with `GITHUB_TOKEN` reached `main` with no CI run, no `sha-` image and
no release-please run. Merged by the App, it starts them like any other merge.

To read the App key, the workflow runs on `pull_request_target`. A run that
Dependabot starts on `pull_request` gets no Actions secrets, and it runs the
PR's own copy of the workflow. `pull_request_target` runs the copy on `main`,
so a PR cannot change the steps that handle the key. In exchange the workflow
must never run the PR's code: it checks out the base commit only, installs
nothing and restores no cache. The key is read by one step, only to queue
an update, or when a bot has already queued a merge or that can't be read, and the
token it mints goes to the steps that queue and withdraw the merge alone. It runs only for PRs into `main`.
`scripts/release-publish.test.mjs` pins these properties, including the exact
list of steps with each action's inputs and the names of each script's environment
variables: adding a step, or changing one of those, fails that test until the list
there is updated, which is the moment to check the step runs none of the PR's code.
If the App secrets are missing, that step fails and a new PR waits for a person.
A merge queued earlier stays queued when withdrawing it fails: when this workflow
fails on a PR, check its auto-merge by hand.

Maintainers must enable repository auto-merge and keep `npm-audit (.)` among the
required checks. Besides its audit, that job reviews a pull request's dependency
changes, checks the links in the docs and checks the pull request's title, so a
failure of any of them blocks the merge. It reads the title when the pull request
is opened, reopened or pushed to. A title edited after that isn't blocked again:
only the `pr-title` check, which isn't required, turns red. After correcting a
refused title, push or reopen the pull request; a rerun still sees the old title.
Install a repository-scoped GitHub App with contents and pull requests write
access; save `RELEASE_APP_ID` and `RELEASE_APP_PRIVATE_KEY` as secrets of the
`release` environment, which only `main` can use.
Allow that App to create `v*` tags through the tag-creation ruleset, while preserving
the separate rules preventing tag updates/deletion. An App token lets release PRs
and GitHub Releases trigger CI; the default `GITHUB_TOKEN` would suppress those runs.
Missing App secrets fail explicitly. Repository settings, secrets, rulesets and
the `production` and `release` environments require maintainer setup. GitHub creates
a missing environment when a workflow names it, but without any protection.

### Why 1.0.0 follows 0.24.1

The maintainers chose `1.0.0`; the commits since `0.24.1` would have made it
`0.25.0`. One commit on `main` carries this footer at the end of its message:

```text
Release-As: 1.0.0
```

Release-please reads the footer only while that commit is newer than the last
release. Once `v1.0.0` is out, the table above decides again: the next `fix` makes
`1.0.1` and the next `feat` makes `1.1.0`. There is nothing to remove afterwards,
which is why this is a footer and not a `release-as` key in
`release-please-config.json`: that key would force the same number on every later
release until someone deleted it.

The footer doesn't open a release PR on its own. The gate still needs a `feat`,
`fix`, `perf` or `deps` commit since the last release.

## One-time release App setup

**Repository administrators only.** Ordinary contributions need no App or secrets
setup. The upstream App already exists; these instructions are for initial setup
on another repository or recovery by its administrators.

Run this **once per repository, not per server**, from a machine with Node and
authenticated GitHub CLI (`gh auth login`). The person running it needs permission
to create an organization GitHub App, create an environment and set its secrets,
install that App, and administer repository rulesets.

Before running the helper, create the environment: **Settings > Environments > New
environment**, named `release`, or open it if a workflow run already created it, because
then it has no protection. Under **Deployment branches and tags** choose **Selected
branches and tags** and add the branch `main` only. Add no required reviewers: both workflows run unattended.

If the App already works with repository secrets, don't run the helper, which would
create a second App; follow [the move](#move-an-existing-install-to-the-environment).
Otherwise preview without making requests or changes:

```sh
node scripts/setup-release-app.mjs --org cseed-org --repo officer-dashboard --dry-run
```

When ready, run the same command without `--dry-run`. Open the printed loopback
URL in a **normal desktop browser on the same machine** and approve GitHub's App
manifest form. If the form cannot be submitted, use the manual fallback below. The helper saves `RELEASE_APP_ID` and
`RELEASE_APP_PRIVATE_KEY` through `gh secret set` using stdin; it never prints or
writes the private key to disk. Follow the printed installation link, select
**Only select repositories**, and select **officer-dashboard** only. The helper
waits up to 10 minutes, verifies that exact repository selection, then adds the
App to **Version tags - owners create** while preserving existing bypass actors.
It leaves **Version tags - immutable** alone.

The default App name is `cseed-release`; change it with `--name`. The server binds
only to `127.0.0.1`, using `--port`, then `PANE_PORT`, then an OS-assigned free port.
If a port is occupied, use `--port 0`. Keep this terminal running during approval
and installation. The loopback callback requires the person to use a browser on
the same machine as the helper.

If both secrets already exist in the environment, the helper stops without making changes. `--force`
intentionally creates a replacement App and overwrites the secrets; it does not
remove the old App or its bypass. If only one secret exists, it stops for manual
recovery unless forced. An installation timeout leaves saved secrets in place but
does not add the bypass: finish installing that App and add its creation bypass
manually, rather than creating another App. Check the terminal's completion message
before merging a release PR. This helper does not enable auto-merge, change the
action allowlist, create labels, or configure the production environment.

### Manual fallback

Use this if the manifest form cannot be submitted. If `cseed-release` already
exists, finish or repair its setup instead of creating a duplicate.

1. Open the organization's **Settings > Developer settings > GitHub Apps > New GitHub App**
   ([organization App form](https://github.com/organizations/cseed-org/settings/apps/new))
   in a normal desktop browser. Set the App name to `cseed-release` and the homepage
   to this repository. Disable the webhook. Under repository permissions, grant
   **Contents: Read and write** and **Pull requests: Read and write**; metadata read
   access is automatic. Restrict installation to this organization.
2. Create the App, record its **App ID** (not client ID), and generate a private key.
   Keep the downloaded PEM file private. Install the App using **Only select repositories**,
   selecting **officer-dashboard** only.
3. Save both secrets in the `release` environment with authenticated GitHub CLI. The first command
   prompts for the App ID; the second reads the PEM file through stdin (Bash):

   ```sh
   gh secret set RELEASE_APP_ID --env release --repo cseed-org/officer-dashboard
   gh secret set RELEASE_APP_PRIVATE_KEY --env release --repo cseed-org/officer-dashboard < /path/to/private-key.pem
   ```

4. In repository **Settings > Rules > Rulesets > Version tags - owners create**,
   add this App to the bypass list with **Always allow**, preserving existing actors.
   Keep **Version tags - immutable** unchanged. Verify both secret names are present
   and the App installation lists only this repository before merging a release PR.

### Move an existing install to the environment

Once, for a repository whose App secrets are still repository secrets:

1. Create the `release` environment as described above.
2. In the App's settings, generate a new private key. Keep the old one for now.
3. Store the App ID and the new key in the environment, with the two commands in
   step 3 of the manual fallback.
4. Merge the change that adds `environment: release` to both workflows.
5. When the **Release please** run of that merge is green, delete both repository
   secrets and re-run it. Now it can only use the environment; if it fails, fix the
   environment and re-run.

   ```sh
   gh secret delete RELEASE_APP_ID --repo cseed-org/officer-dashboard
   gh secret delete RELEASE_APP_PRIVATE_KEY --repo cseed-org/officer-dashboard
   gh run rerun <run-id> --repo cseed-org/officer-dashboard
   ```

6. When the re-run is green, delete the old App key.
