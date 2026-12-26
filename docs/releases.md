# Releases and dependency updates

Every push to `main` runs release-please, which keeps one release PR up to date with `CHANGELOG.md`,
`version.txt`, the release manifest, both Node package versions and their lockfiles. Only `feat`,
`fix`, `perf` and `deps` commits propose a release or appear in its notes. The gate
(`scripts/release-gate.mjs`) skips the release PR while no commit since the last tag has one of these
types, breaking markers on other types included.

**To release:** review the proposed version and notes, wait for the required checks, then squash merge
the release PR with its generated `chore(main): release ...` title. A person always merges it.

Release-please then creates the immutable `vX.Y.Z` tag and the GitHub Release. The image workflow
(`release-publish.yml`) waits up to 75 minutes for that commit's main CI run, then promotes the image
that run recorded to the version tags. It builds nothing. The GitHub Release can exist before the
image tags do. If the workflow times out while CI is still running, rerun it from Actions once CI is
green, and keep the release and tag. Publishing a release does not deploy it: production has its own
approval ([Update the dashboard](deploy/updating.md#2-approve-the-new-version-in-github)).

A rerun uses the workflow file of its release's tag. For `v1.1.1` and older, check first that
**Actions > Publish release image** shows no waiting or running run: the next run could replace it.

## What a release carries

| Part | Where | Made by |
| --- | --- | --- |
| Notes and the `vX.Y.Z` tag | the GitHub Release | release-please, when a person merges the release PR |
| App image `ghcr.io/cseed-org/officer-dashboard:X.Y.Z` | GHCR | `release-publish.yml`, promoting the digest main CI built |
| Release package `officer-dashboard-X.Y.Z.tar.gz`, `.zip` and `SHA256SUMS` | release assets, linked from a **Downloads** section in the notes | `release-package.yml` |

The package is the tagged source, without the tests, what only tests or CI use, the screenshots and the release
CLI's lockfile. It holds no binary and no image. What it leaves out are the `export-ignore` lines in
`.gitattributes`, and nothing else; links to those files in the packaged docs go to GitHub at the tag. Packaging
fails if another image is in it or it passes 15 MB: add an `export-ignore` line. Point people at the Downloads
section, not at GitHub's own **Source code** links, whose docs can have dead links.

**Running the tests needs the repository.** The package keeps one set, in `server/internal/setup/sinkbundle`,
because building the image runs it. `scripts/release-package.test.mjs` fails when another test file would ship.

A package has no git history. The updater is unaffected, but refreshing the installed scripts means
downloading the newer package
([Fresh install](deploy/fresh-install.md#install-from-a-release-package-instead-of-git-clone)).

### Image tags

- For every commit on `main` that passes its checks, CI builds `:sha-<7-character commit>` with SBOM and
  build provenance, and moves `:main` to it if the commit is still the newest.
- A stable release promotes that same digest to `:X.Y.Z`, `:X.Y`, `:X` and `:latest`, with a GitHub
  attestation. The last three move only when it is the highest stable release in their scope.
  Prereleases get no tags. Promotion fails rather than point `:X.Y.Z` at another build.
- Tags can move, so **pin deployments by digest**.
- CI keeps the recorded digest for 90 days, so a release can be promoted, or promoted again, only within
  90 days of that CI run.
- `dashboard version` in the image prints the source commit, because promotion never rebuilds.

### Verify an image

The registry package is private: [sign in](deploy/fresh-install.md#sign-in-to-the-private-image-registry)
first. Then, with the GitHub CLI and the release's number:

```sh
IMAGE=ghcr.io/cseed-org/officer-dashboard
DIGEST=$(docker buildx imagetools inspect "$IMAGE:X.Y.Z" --format '{{.Manifest.Digest}}')
gh attestation verify "oci://$IMAGE@$DIGEST" --owner cseed-org \
  --signer-workflow cseed-org/officer-dashboard/.github/workflows/release-publish.yml
```

### Verify a download

A release's files can be replaced after publication, so verify a download by its build provenance:

```sh
gh attestation verify officer-dashboard-X.Y.Z.tar.gz --repo cseed-org/officer-dashboard \
  --signer-workflow cseed-org/officer-dashboard/.github/workflows/release-package.yml
```

`sha256sum -c SHA256SUMS --ignore-missing` only finds a damaged download, because `SHA256SUMS` can be
replaced along with the files.

### Rerun or backfill a package

Packaging runs when a release is published and never blocks the image. To run it again, or for an older
release: **Actions > Attach release package > Run workflow** with the tag, or
`gh workflow run release-package.yml -f tag=vX.Y.Z`. It replaces the three assets and the Downloads
section, never the release or the tag. The packaging script and `.gitattributes` come from `main`.
Checksums and attestations can differ from the earlier run's.

To try it locally without touching GitHub:

```sh
node scripts/release-package.mjs build --ref HEAD --out /tmp/package --snapshot
```

## How the number is chosen

| Merged since the last release | Next number |
| --- | --- |
| only `fix`, `perf` or `deps` | the patch goes up: `1.2.3` to `1.2.4` |
| at least one `feat` | the minor goes up: `1.2.3` to `1.3.0` |
| a breaking change (`!` or a `BREAKING CHANGE` footer) on one of those types | the major goes up: `1.2.3` to `2.0.0` |
| only `docs`, `ci`, `chore`, `test` and the other hidden types | no release |

To choose a number yourself, put the footer `Release-As: X.Y.Z` at the end of one commit message on
`main`. Release-please reads it only until that release is out, so there is nothing to remove. Don't use
the `release-as` key in `release-please-config.json`: it forces the same number until someone deletes it.
The footer opens no release PR by itself; the gate still needs a `feat`, `fix`, `perf` or `deps` commit.

Packaging checks the number before it attaches anything: the tag must be `v` + `version.txt`, both
`package.json` files must match, and it must be greater than every other stable release (a manual run
skips this last check).

## When the membership database's structure changes

**Remove**, **Undo** and **Delete** on the Members page work on the Cloudflare D1 database
`cseed-membership`, whose schema isn't in this repository. Check it again whenever a table, column or
trigger there changes. This only reads, and returns no member data:

```sql
SELECT type, name, tbl_name, sql FROM sqlite_master;
```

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

   - one on `UPDATE`, because Remove, Undo and Delete never send one (merging does: step 6);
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

   Run one count for each check. If a count isn't 0, settle those records or the check first.
4. **Other tables about the same people.** Look for tables with a person ID, name or email and
   no foreign key. Delete leaves their rows, so someone has to decide what happens to them.
5. **Columns.** None of these tables has a generated column. The dashboard refuses Remove if the
   member has rows in one that does.
6. **Merging** also changes rows. It refuses, and names the trigger or the table, when:

   - a trigger on `UPDATE` of `People` or `Membership_submissions` does more than check or count. A check
     writes nothing and can only `RAISE(ABORT, …)`; counting is as in step 3, and may name columns (`UPDATE OF`);
   - a foreign key to one of the two has an `ON UPDATE` or `ON DELETE` action;
   - `People` has another unique column than `person_id` and `uw_email`, or `Membership_submissions` another
     unique rule about the member than one form each;
   - the record that goes has rows in a linked table that has such a trigger, or where `person_id` is part of the
     primary key or a unique rule.

   The tests run on a copy of the site's migrations, `server/internal/api/testdata/membership-site/`. Copy a new
   migration there and run `go test ./internal/api -run Merge` before the site gets it.

The dashboard makes two reads before every removal. Run both against the real D1 API: if it refuses
either, Remove refuses everyone.

```sql
PRAGMA table_xinfo("People");
PRAGMA foreign_key_list("Membership_submissions");
```

## Dependency updates

Dependabot looks for new versions weekly and proposes one once it has been out for seven days. Security
updates don't wait. It uses `deps:` and `deps-dev:` titles.

**What merges by itself.** `dependabot-automerge.yml` queues a minor or patch update for auto-merge. It
still needs every required check and approval. A later push by Dependabot is checked again, and the
queued merge is withdrawn if the update no longer qualifies. A later push by a person is **not**
inspected: pushing to a queued Dependabot branch approves what you pushed.

**What a person reviews and merges:**

- major updates (labelled `major-update`), and updates whose type Dependabot does not give, which is
  common for Docker digests and tags such as `26-bookworm-slim`;
- GitHub Actions updates and the release-please CLI in `.github/release-please`: they run inside the
  workflows;
- Compose image updates;
- Playwright: move the image in `compose.dev.yaml` with it.

**What gets no proposal:** `registry:3` and the Python test image, pinned by digest and used only in CI:
refresh them by hand. Nor does a new Node major: a person moves every pin together, to an even (LTS) major.

**The workflow handles the App key, so it must never run the PR's code.** It runs on
`pull_request_target`, checks out the base commit only, installs nothing and restores no cache.
`scripts/release-publish.test.mjs` pins the list of steps, their inputs and their environment variables:
when you change one, check that no step runs the PR's code, then update the list. The App's token queues
the merge, because a merge queued with `GITHUB_TOKEN` starts no CI, image or release run on `main`. When
this workflow fails on a PR, check that PR's auto-merge by hand: a merge queued earlier stays queued.

## Repository settings

Maintainers set these up; the repository can't.

- Enable auto-merge, and keep `npm-audit (.)` among the required checks. That job also reviews
  dependency changes, checks the links in the docs and checks the pull request's title. It reads the
  title only when the pull request is opened, reopened or pushed to: after correcting a refused title,
  push or reopen it.
- Install the release App with contents and pull requests write access, and save `RELEASE_APP_ID` and
  `RELEASE_APP_PRIVATE_KEY` as secrets of the `release` environment, which only `main` can use. Without
  them the workflows fail.
- Allow the App to create `v*` tags in the tag-creation ruleset. Keep the rules against updating and
  deleting tags.
- Protect the `production` and `release` environments. GitHub creates a missing environment when a
  workflow names it, but without any protection.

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

If the App already works, don't run the helper, which would create a second one. Otherwise preview
without making requests or changes:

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
