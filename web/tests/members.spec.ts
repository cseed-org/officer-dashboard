import { test, expect } from "@playwright/test";
import { devLogin, devLoginSkipTour, isPhone, openFilters, useTheme, overflow, THEMES } from "./helpers";
import { directory, person } from "./person-fixture";
import { defaultWidgetLayout } from "../src/ui/widgets/catalog";

const makeMember = (n: number) => ({
  person_id: `person-${n}`,
  first_name: `Member ${String(n).padStart(4, "0")}`,
  last_name: "Seed",
  preferred_name: null,
  uw_email: `member${n}@uw.example`,
  cs_email: null,
  personal_email: null,
  major: n % 2 ? "Computer Science" : "Design",
  grad_year: n % 2 ? "2028" : "2029",
  campus: n % 2 ? "Seattle" : "Bothell",
  pronouns: null,
  demographics: null,
  join_date: "2026-10-31",
  agreed_to_membership_agreement: 1,
  has_been_cseed_officer: n % 5 === 0 ? 1 : 0,
});
const members = Array.from({ length: 1001 }, (_, n) => makeMember(n));

for (const theme of THEMES) {
  test(`Members directory, pagination, filters and read-only detail · ${theme}`, async ({
    page,
  }) => {
    await useTheme(page, theme);
    await devLogin(page, "officer");
    await page.route("**/api/members?*", async (route) => {
      const q = new URL(route.request().url()).searchParams;
      const items = members.filter(
        (m) =>
          (!q.get("q") ||
            `${m.first_name} ${m.last_name} ${m.uw_email}`
              .toLowerCase()
              .includes(q.get("q")!.toLowerCase())) &&
          (!q.get("campus") || m.campus === q.get("campus")) &&
          (!q.get("gradYear") || m.grad_year === q.get("gradYear")) &&
          (!q.get("officer") ||
            Boolean(m.has_been_cseed_officer) === (q.get("officer") === "yes")),
      );
      const offset = Number(q.get("offset") || 0),
        limit = Number(q.get("limit") || 25);
      await route.fulfill({
        json: {
          officers: [],
          officerRows: [],
          items: items.slice(offset, offset + limit),
          total: items.length,
          offset,
          limit,
          connected: true,
          lastSync: Date.now(),
          syncError: "",
          stuckMerges: [],
          facets: {
            campus: ["Bothell", "Seattle"],
            grad_year: ["2028", "2029"],
          },
        },
      });
    });
    await page.route("**/api/members/person-*", (route) =>
      route.fulfill({
        json: {
          member: members.find((m) =>
            route.request().url().endsWith(m.person_id),
          ),
        },
      }),
    );
    await page.goto("/members");
    await expect(
      page.getByRole("status").filter({ hasText: "1–25 of 1,001" }),
    ).toBeVisible();
    await expect(page.locator("tbody tr")).toHaveCount(25);
    const visibleName = await page
      .locator(".person-name")
      .first()
      .boundingBox();
    expect(visibleName).not.toBeNull();
    expect(visibleName!.x).toBeGreaterThanOrEqual(0);
    expect(visibleName!.x + visibleName!.width).toBeLessThanOrEqual(
      page.viewportSize()!.width,
    );
    await expect(page.locator('[data-people-card="members"]')).toHaveJSProperty(
      "scrollLeft",
      0,
    );
    await expect(page.getByRole("link", { name: "Export CSV" })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Sync now" })).toHaveCount(0);
    const next = page.getByRole("button", { name: "Next", exact: true });
    await next.focus();
    await next.click();
    await expect(
      page.getByRole("status").filter({ hasText: "26–50" }),
    ).toBeVisible();
    await expect(next).toBeFocused();
    await page.getByRole("button", { name: "Previous", exact: true }).click();
    await page.getByLabel("Search members").fill("member1000@uw.example");
    await expect(page.locator("tbody tr")).toHaveCount(1);
    await page.getByRole("button", { name: "Member 1000 Seed" }).click();
    const drawer = page.locator("#member-detail[open]");
    await expect(drawer.locator("[data-person-stats]")).toContainText("Oct 31, 2026");
    await expect(drawer).toContainText("Has been officerYes");
    // Officers read the record; only Edit officers shows the Manage tab and its edit form.
    await expect(drawer.getByRole("tab", { name: "Manage" })).toHaveCount(0);
    await expect(drawer.getByLabel("Audit note")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await openFilters(page);
    await page.getByRole("button", { name: "Clear filters" }).click();
    // Only there while something is set.
    await expect(page.getByRole("button", { name: "Clear filters" })).toHaveCount(0);
    await page
      .getByRole("combobox", { name: "Campus", exact: true })
      .selectOption("Seattle");
    await expect(
      page.getByRole("status").filter({ hasText: "1–25 of 500" }),
    ).toBeVisible();
    expect(await overflow(page)).toEqual([]);
  });
  test(`Manage keeps edits after D1 failure · ${theme}`, async ({
    page,
  }) => {
    await useTheme(page, theme);
    await devLogin(page, "coordinator");
    const member = makeMember(1);
    let writes = 0;
    await directory(page, [member]);
    await page.route("**/api/members/person-1", async (route) => {
      if (route.request().method() === "PATCH") {
        writes++;
        const body = route.request().postDataJSON();
        expect(body.auditNote).toBe("Correcting major");
        expect(body.major).toBe("Mathematics");
        expect(body.join_date).toBeUndefined();
        await route.fulfill({
          status: 502,
          json: {
            error: {
              code: "internal",
              message:
                "D1 did not confirm the update. Your edits are kept. Sync before retrying.",
            },
          },
        });
      } else await route.fulfill({ json: { member } });
    });
    await page.goto("/members");
    await page.getByRole("button", { name: "Member 0001 Seed", exact: true }).click();
    const drawer = page.locator("#member-detail[open]");
    await drawer.getByRole("tab", { name: "Manage", exact: true }).click();
    await expect(drawer.getByLabel("Join date", { exact: true })).toHaveCount(
      0,
    );
    await drawer.getByLabel("Major", { exact: true }).fill("Mathematics");
    await drawer.getByLabel("Audit note").fill("Correcting major");
    await drawer.getByRole("button", { name: "Review changes" }).click();
    await drawer
      .getByRole("button", { name: "Confirm and write to D1" })
      .click();
    await expect(drawer.getByRole("alert")).toContainText(
      "Your edits are kept",
    );
    await drawer.getByRole("button", { name: "Back to edit" }).click();
    await expect(drawer.getByLabel("Major", { exact: true })).toHaveValue(
      "Mathematics",
    );
    await expect(drawer.getByLabel("Audit note")).toHaveText(
      "Correcting major",
    );
    expect(writes).toBe(1);
    expect(await overflow(page)).toEqual([]);
  });
  test(`Officers are listed with members, deduped by email · ${theme}`, async ({ page }) => {
    await useTheme(page, theme);
    await devLogin(page, "officer");
    const matched = makeMember(1);
    const other = makeMember(2);
    await page.route("**/api/members?*", (route) => {
      const filtered = !!new URL(route.request().url()).searchParams.get("campus");
      return route.fulfill({
        json: {
          officers: [
            { id: "u-1", name: "Priya Shah", title: "Treasurer", subteams: ["Finance"], email: "priya@uw.example", memberId: matched.person_id },
            { id: "u-2", name: "Sam Rivera", title: null, subteams: [], email: "sam@uw.example", memberId: null },
          ],
          officerRows: filtered ? [] : [{ id: "u-2", name: "Sam Rivera", title: null, subteams: [], email: "sam@uw.example", memberId: null }],
          items: [matched, other],
          total: filtered ? 2 : 3,
          limit: 25,
          offset: 0,
          connected: true,
          lastSync: Date.now(),
          syncError: "",
          stuckMerges: [],
          facets: { campus: ["Seattle"], grad_year: ["2028"] },
        },
      });
    });
    await page.goto("/members");
    // 2 member rows + 1 officer without a member row; the matched officer is not repeated.
    await expect(page.locator("tbody tr")).toHaveCount(3);
    await expect(page.getByRole("status").filter({ hasText: "1–3 of 3" })).toBeVisible();
    await expect(page.locator("[data-officer-row]")).toHaveCount(1);
    await expect(page.locator("[data-officer-row]")).toContainText("Sam Rivera");
    await expect(page.locator("[data-officer-row] [data-officer-badge]")).toHaveText("Officer");
    // The member row that shares the officer's email carries the badge instead.
    await expect(page.locator("tbody tr", { hasText: "Member 0001" }).locator("[data-officer-badge]")).toHaveText("Officer");
    await expect(page.locator("tbody tr", { hasText: "Member 0002" }).locator("[data-officer-badge]")).toHaveCount(0);
    // Narrowing by a member-only field drops the officer-only line.
    await openFilters(page);
    await page.getByRole("combobox", { name: "Campus", exact: true }).selectOption("Seattle");
    await expect(page.locator("[data-officer-row]")).toHaveCount(0);
    expect(await overflow(page)).toEqual([]);
  });
  // Layout persistence moved to home-grid.spec.ts, which resets the layout before each test.
  test(`Disconnected Cloudflare widget · ${theme}`, async ({ page }) => {
    await useTheme(page, theme);
    await devLogin(page, "officer");
    const res = await page.request.put("/api/me/prefs", {
      data: { widgetLayout: [{ id: "web-analytics", size: "2x2" }] },
      timeout: 15_000,
    });
    expect(res.ok()).toBe(true);
    // Restore the shared officer's layout even when an assertion fails, so later specs
    // (purchase-deadline's Home check) never inherit a one-widget layout.
    try {
      await page.goto("/");
      const w = page.locator('[data-widget="web-analytics"]');
      // Disconnected: the empty state and the connection help, no sync footer.
      await expect(w).toContainText("Not connected yet");
      await expect(w.locator("summary")).toHaveText("Connection details");
      await expect(w).not.toContainText("Synced daily");
      expect(await overflow(page)).toEqual([]);
    } finally {
      await page.request.put("/api/me/prefs", { data: { widgetLayout: defaultWidgetLayout }, timeout: 15_000 });
    }
  });
}

test("Members: removing an email says which events stay with the member", async ({ page }) => {
  const member = { ...makeMember(1), first_name: "Ann", personal_email: "wrong@mail.example" as string | null };
  await devLogin(page, "coordinator");
  await directory(page, [member]);
  await page.route("**/api/members/person-1", (route) => {
    if (route.request().method() !== "PATCH") return route.fulfill({ json: { member } });
    expect(route.request().postDataJSON().personal_email).toBeNull();
    member.personal_email = null;
    return route.fulfill({ json: { member, eventsMoved: 0, eventsKept: 2, emailsShared: [] } });
  });
  await page.goto("/members");
  await page.getByRole("button", { name: "Ann Seed", exact: true }).click();
  const drawer = page.locator("#member-detail[open]");
  await drawer.getByRole("tab", { name: "Manage", exact: true }).click();
  await drawer.getByLabel("Personal email", { exact: true }).fill("");
  await drawer.getByLabel("Audit note").fill("Not theirs");
  await drawer.getByRole("button", { name: "Review changes" }).click();
  await drawer.getByRole("button", { name: "Confirm and write to D1" }).click();
  // In the drawer, which covers the page's own status line.
  const saved = drawer.getByText("2 events under the removed email stay with Ann, and will move only if that email is added to another member.");
  await expect(saved).toBeVisible();
  await expect(saved).toBeInViewport({ ratio: 1 });
});

test("Members: a corrected email that another member has too is named", async ({ page }) => {
  const member = { ...makeMember(1), first_name: "Ann", personal_email: "old@mail.example" };
  await devLogin(page, "coordinator");
  await directory(page, [member]);
  await page.route("**/api/members/person-1", (route) => {
    if (route.request().method() !== "PATCH") return route.fulfill({ json: { member } });
    member.personal_email = route.request().postDataJSON().personal_email;
    return route.fulfill({ json: { member, eventsMoved: 0, eventsKept: 0, emailsShared: [{ email: "ben@mail.example", member: "Ben Ray" }] } });
  });
  await page.goto("/members");
  await page.getByRole("button", { name: "Ann Seed", exact: true }).click();
  const drawer = page.locator("#member-detail[open]");
  await drawer.getByRole("tab", { name: "Manage", exact: true }).click();
  await drawer.getByLabel("Personal email", { exact: true }).fill("ben@mail.example");
  await drawer.getByLabel("Audit note").fill("Swapped");
  await drawer.getByRole("button", { name: "Review changes" }).click();
  await drawer.getByRole("button", { name: "Confirm and write to D1" }).click();
  const saved = drawer.getByText("ben@mail.example is also on Ben Ray's record. Until only one of them has it, its events may show under the wrong member.");
  await expect(saved).toBeVisible();
  await expect(saved).toBeInViewport({ ratio: 1 });
});

test("Members: sync problems keep their full notice, and nothing found offers Clear filters", async ({ page }, info) => {
  await devLogin(page, "officer");
  const sync = { connected: true, lastSync: new Date("2026-12-09T14:00:00Z").getTime() as number | null, syncError: "D1 did not answer" };
  await directory(page, [makeMember(1)], sync);
  const notice = page.locator("[data-sync-notice]");
  await page.goto("/members");
  await expect(notice).toContainText("The latest sync failed. Showing the last successful mirror, from Dec 9");
  Object.assign(sync, { lastSync: Date.now() - 3 * 86_400_000, syncError: "" });
  await page.reload();
  await expect(notice).toContainText("It should run every day, so this list may be out of date.");
  Object.assign(sync, { connected: false, lastSync: null });
  await page.reload();
  await expect(notice).toContainText("Not connected.");
  Object.assign(sync, { connected: true, lastSync: Date.now() });
  await page.reload();
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await expect(notice).toHaveCount(0);
  // The sync time is in the toolbar, and under the list on phones.
  await expect(info.project.name === "phone" ? page.locator(".members-synced") : page.locator("[data-members-sync]")).toHaveText(/^Synced /);
  expect(Math.round((await page.locator("tbody tr").boundingBox())!.height)).toBe(info.project.name === "phone" ? 64 : 48);
  await page.getByLabel("Search members").fill("nobody");
  await expect(page.getByText("No members match.")).toBeVisible();
  await page.locator(".people-empty").getByRole("button", { name: "Clear filters" }).click();
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await expect(page.getByLabel("Search members")).toHaveValue("");
});

test("Members: a failed Sync now keeps its reason on screen", async ({ page }) => {
  await devLoginSkipTour(page, "coordinator");
  const lists = await directory(page, [makeMember(1)]);
  await page.route("**/api/cloudflare/sync", (route) => route.fulfill({ status: 409, json: { error: { code: "conflict", message: "A sync or member update is already running" } } }));
  await page.goto("/members");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  const before = lists.length;
  await page.getByRole("button", { name: "Sync now" }).click();
  await expect.poll(() => lists.length).toBeGreaterThan(before);
  await expect(page.locator("[data-people-card='members']")).not.toHaveAttribute("aria-busy", "true");
  await expect(page.getByRole("alert")).toHaveText("A sync or member update is already running");
});

test("Members: a list that never loaded shows the shared error, and a later failure keeps the rows", async ({ page }) => {
  await devLoginSkipTour(page, "coordinator");
  let fail = true;
  await directory(page, [makeMember(1)]);
  await page.route("**/api/members?*", (route) =>
    fail ? route.fulfill({ status: 500, json: { error: { code: "internal", message: "The list failed." } } }) : route.fallback(),
  );
  await page.route("**/api/cloudflare/sync", (route) => route.fulfill({ json: { ok: true, connected: true } }));
  await page.goto("/members");
  const failed = page.locator('.members-page [data-state="error"]');
  await expect(failed).toContainText("The list failed.");
  await expect(page.locator("[data-people-card]")).toHaveCount(0);
  fail = false;
  await failed.getByRole("button", { name: "Try again" }).click();
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await expect(failed).toHaveCount(0);
  fail = true;
  await page.getByRole("button", { name: "Sync now" }).click();
  await expect(page.locator("[data-people-card]").getByRole("alert")).toContainText("The list failed.");
  await expect(page.locator("tbody tr")).toHaveCount(1);
});

test("Members: a person link shows why the list failed, and tries again", async ({ page }) => {
  await devLogin(page, "officer");
  let fail = true;
  await directory(page, [makeMember(1)]);
  await page.route("**/api/members?*", (route) =>
    fail ? route.fulfill({ status: 500, json: { error: { code: "internal", message: "The list failed." } } }) : route.fallback(),
  );
  await page.goto("/members?person=person-1");
  const drawer = page.locator("#member-detail[open]");
  await expect(drawer.getByRole("alert")).toContainText("The list failed.");
  fail = false;
  await drawer.getByRole("button", { name: "Try again" }).click();
  await expect(drawer.getByRole("heading", { level: 2, name: "Member 0001 Seed" })).toBeVisible();
});

test("Members: a member that fails to load can be tried again", async ({ page }) => {
  await devLogin(page, "officer");
  let fail = true;
  await directory(page, [makeMember(1)]);
  await page.route("**/api/members/person-1", (route) =>
    fail ? route.fulfill({ status: 500, json: { error: { code: "internal", message: "The member failed." } } }) : route.fallback(),
  );
  await page.goto("/members?person=person-1");
  const drawer = page.locator("#member-detail[open]");
  await expect(drawer.getByRole("alert")).toContainText("The member failed.");
  fail = false;
  await drawer.getByRole("button", { name: "Try again" }).click();
  await expect(drawer.getByRole("heading", { level: 2, name: "Member 0001 Seed" })).toBeVisible();
});

test("Members: losing the only row of the last page goes to the page before it", async ({ page }) => {
  await devLoginSkipTour(page, "coordinator");
  let people = members.slice(0, 26);
  await page.route("**/api/members?*", (route) => {
    const offset = Number(new URL(route.request().url()).searchParams.get("offset"));
    return route.fulfill({ json: { officers: [], officerRows: [], items: people.slice(offset, offset + 25), total: people.length, limit: 25, offset, connected: true, lastSync: Date.now(), syncError: "", stuckMerges: [], facets: { campus: [], grad_year: [] } } });
  });
  await page.route("**/api/cloudflare/sync", (route) => route.fulfill({ json: { ok: true, connected: true } }));
  await page.goto("/members");
  await page.getByRole("button", { name: "Next", exact: true }).click();
  await expect(page.getByRole("status").filter({ hasText: "26–26 of 26" })).toBeVisible();
  // A removal and an undo read the list again as a sync does.
  people = people.slice(0, 25);
  await page.getByRole("button", { name: "Sync now" }).click();
  await expect(page.getByRole("status").filter({ hasText: "1–25 of 25" })).toBeVisible();
  await expect(page.locator("tbody tr")).toHaveCount(25);
  // With nobody left there is only the first page.
  people = [];
  await page.getByRole("button", { name: "Sync now" }).click();
  await expect(page.getByText("No members yet")).toBeVisible();
});

for (const theme of THEMES) {
  test(`Members: several long majors keep the rows even, and all of them can be read · ${theme}`, async ({ page }) => {
    const majors = "Aeronautics & Astronautics, HCDE / Design, Health Informatics and Health Information Management";
    await useTheme(page, theme);
    await devLoginSkipTour(page, "officer");
    await directory(page, [person("m-one", "Quinn"), person("m-many", "Marlo", { major: majors })]);
    await page.goto("/members");
    const rows = page.locator("[data-person-row]");
    await expect(rows).toHaveCount(2);
    const [one, many] = await rows.evaluateAll((all) => all.map((r) => Math.round(r.getBoundingClientRect().height)));
    expect(many).toBe(one);
    expect(await overflow(page)).toEqual([]);
    if (!isPhone(page)) await expect(rows.nth(1).getByTitle(majors, { exact: true })).toBeVisible();
    else await expect(rows.nth(1).getByText(", 2027")).toBeInViewport({ ratio: 1 });
    await page.getByRole("button", { name: "Marlo Seed", exact: true }).click();
    const text = page.locator("#member-detail[open] .person-sub");
    await expect(text).toHaveText(majors);
    expect(await text.evaluate((p) => p.scrollWidth <= p.clientWidth)).toBe(true);
    expect(await overflow(page)).toEqual([]);
  });
}

test("Members: several majors are typed with commas, and the form shows them as the server saved them", async ({ page }) => {
  const before = person("m-one", "Quinn");
  await devLoginSkipTour(page, "coordinator");
  await directory(page, [before]);
  let sent: unknown;
  await page.route("**/api/members/m-one", (route) => {
    if (route.request().method() !== "PATCH") return route.fallback();
    sent = route.request().postDataJSON();
    return route.fulfill({ json: { member: { ...before, major: "HCDE / Design, Informatics" }, eventsMoved: 0, eventsKept: 0, emailsShared: [] } });
  });
  await page.goto("/members?person=m-one");
  const drawer = page.locator("#member-detail[open]");
  await drawer.getByRole("tab", { name: "Manage", exact: true }).click();
  const major = drawer.getByLabel("Major", { exact: true });
  await expect(major).toHaveAccessibleDescription("Separate several majors with commas.");
  await major.fill("HCDE / Design ,Informatics,");
  await drawer.getByLabel("Audit note").fill("Asked for it");
  await drawer.getByRole("button", { name: "Review changes" }).click();
  await page.getByRole("button", { name: "Confirm and write to D1" }).click();
  await expect(major).toHaveValue("HCDE / Design, Informatics");
  expect(sent).toMatchObject({ major: "HCDE / Design ,Informatics," });
});
