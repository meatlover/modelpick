// The Accounts tab in a real browser against the live back end. Every test
// starts its own server, acts the way a user does and then reads config.json.
const fs = require("node:fs");
const { test, expect } = require("@playwright/test");
const { startServer, login, act } = require("./helpers");
const { expectConfig, expectUnchanged, readConfig, handEdit } = require("./config");

let server;

test.beforeEach(async ({ page }) => {
  server = await startServer("live");
  await login(page, server.url);
  await page.getByRole("link", { name: "Accounts", exact: true }).click();
  await expect(page.getByRole("list", { name: "Accounts" })).toBeVisible();
});

test.afterEach(async () => {
  if (server) await server.stop();
  server = null;
});

const rows = (page) => page.getByRole("list", { name: "Accounts" }).getByRole("listitem");

test("add an account", async ({ page }) => {
  const add = page.getByRole("region", { name: "Add account" });
  await add.getByLabel("Name").fill("claude-work");
  await add.getByLabel("Vendor").selectOption("claude");
  await add.getByLabel("Config dir").fill("~/.claude-work");
  await add.getByRole("button", { name: "Add", exact: true }).click();
  await expectConfig(server.configPath, (c) => c.accounts["claude-work"],
    { vendor: "claude", config_dir: "~/.claude-work" }, "the account is in the file");
  await expectConfig(server.configPath, (c) => Object.keys(c.accounts).sort(),
    ["claude-main", "claude-spare", "claude-work", "codex-main", "go-1", "go-2"], "the others are kept");
  await expect(rows(page).filter({ hasText: "claude-work" })).toHaveCount(1);
});

test("add an OpenCode login account", async ({ page }) => {
  const add = page.getByRole("region", { name: "Add account" });
  await add.getByLabel("Name").fill("go-login");
  await add.getByLabel("Vendor").selectOption("opencode-go");
  await add.getByLabel("Login").selectOption("OpenCode login");
  await expect(add.getByRole("textbox", { name: "Key file" })).toHaveCount(0);
  await add.getByRole("button", { name: "Add", exact: true }).click();
  await expectConfig(server.configPath, (c) => c.accounts["go-login"], { vendor: "opencode-go" },
    "the account has no key file or line");
  await expect(rows(page).filter({ hasText: "go-login" })).toContainText("OpenCode login");
});

test("add a key file account", async ({ page }) => {
  const add = page.getByRole("region", { name: "Add account" });
  await add.getByLabel("Name").fill("go-file");
  await add.getByLabel("Vendor").selectOption("opencode-go");
  await add.getByLabel("Login").selectOption("Key file");
  await add.getByRole("textbox", { name: "Key file" }).fill("~/.ssh/other-key");
  await add.getByRole("spinbutton", { name: "Key line" }).fill("4");
  await add.getByRole("button", { name: "Add", exact: true }).click();
  await expectConfig(server.configPath, (c) => c.accounts["go-file"],
    { vendor: "opencode-go", key_file: "~/.ssh/other-key", key_line: 4 }, "both are in the file");
});

test("a login account, then a key file account on the defaults", async ({ page }) => {
  const add = page.getByRole("region", { name: "Add account" });
  const addBtn = add.getByRole("button", { name: "Add", exact: true });
  await add.getByLabel("Name").fill("go-login");
  await act(page, () => addBtn.click());
  await expect(rows(page).filter({ hasText: "go-login" })).toContainText("fake: go-login");
  await add.getByLabel("Login").selectOption("Key file");
  await add.getByLabel("Name").fill("go-file");
  await act(page, () => addBtn.click());
  await expectConfig(server.configPath, (c) => c.accounts["go-file"],
    { vendor: "opencode-go", key_file: "~/.ssh/opencode-go-api", key_line: 3 }, "the defaults are in the file");
  const row = rows(page).filter({ hasText: "go-file" });
  await expect(row).toContainText("key line 3 of 3");
  await expect(rows(page).filter({ hasText: "go-login" })).toContainText("OpenCode login");
});

test("with a login account present, the Login choice defaults to Key file", async ({ page }) => {
  const add = page.getByRole("region", { name: "Add account" });
  await add.getByLabel("Vendor").selectOption("opencode-go");
  await expect(add.getByLabel("Login")).toHaveValue("OpenCode login");
  await add.getByLabel("Name").fill("go-login");
  await act(page, () => add.getByRole("button", { name: "Add", exact: true }).click());
  await add.getByLabel("Vendor").selectOption("claude");
  await add.getByLabel("Vendor").selectOption("opencode-go");
  await expect(add.getByLabel("Login")).toHaveValue("Key file");
});

test("remove an unused account", async ({ page }) => {
  await page.getByRole("button", { name: "Remove account claude-spare" }).click();
  await expectConfig(server.configPath, (c) => Object.keys(c.accounts).sort(),
    ["claude-main", "codex-main", "go-1", "go-2"], "only claude-spare is gone");
  await expect(rows(page).filter({ hasText: "claude-spare" })).toHaveCount(0);
});

const FIRST = "Remove account go-2 and the choices that use it?";
const LINE = "tester: choice 2 (opencode-go/deepseek-v4.1)";

async function openRemoveGo2(page) {
  const btn = page.getByRole("button", { name: "Remove account go-2" });
  await btn.click();
  const dlg = page.getByRole("dialog", { name: FIRST });
  await expect(dlg).toBeVisible();
  await expect(dlg).toContainText(LINE);
  await expect(dlg.getByRole("button", { name: "Remove account and 1 choice", exact: true })).toBeVisible();
  return { btn, dlg };
}

test("removing a used account asks first; Cancel changes nothing", async ({ page }) => {
  const before = fs.readFileSync(server.configPath, "utf8");
  const { btn, dlg } = await openRemoveGo2(page);
  await dlg.getByRole("button", { name: "Cancel" }).click();
  await expect(dlg).toHaveCount(0);
  await expect(btn).toBeFocused();
  await expect(rows(page).filter({ hasText: "go-2" })).toHaveCount(1);
  expectUnchanged(server.configPath, before);
  await expectConfig(server.configPath, (c) => Object.keys(c.accounts).includes("go-2"), true, "go-2 stays");
  await expectConfig(server.configPath, (c) => c.profiles.tester.length, 3, "tester is unchanged");
});

test("Escape cancels the remove dialog", async ({ page }) => {
  const before = fs.readFileSync(server.configPath, "utf8");
  const { btn, dlg } = await openRemoveGo2(page);
  await page.keyboard.press("Escape");
  await expect(dlg).toHaveCount(0);
  await expect(btn).toBeFocused();
  expectUnchanged(server.configPath, before);
});

test("confirming removes the account and its choices", async ({ page }) => {
  const { dlg } = await openRemoveGo2(page);
  const tester = readConfig(server.configPath).profiles.tester;
  await dlg.getByRole("button", { name: "Remove account and 1 choice", exact: true }).click();
  await expectConfig(server.configPath, (c) => Object.keys(c.accounts).sort(),
    ["claude-main", "claude-spare", "codex-main", "go-1"], "only go-2 is gone");
  await expectConfig(server.configPath, (c) => c.profiles.tester, [tester[0], tester[2]],
    "tester lost only its second choice");
  await expect(rows(page).filter({ hasText: "go-2" })).toHaveCount(0);
});

test("a profile left with no choice is named in the dialog and removed too", async ({ page }) => {
  handEdit(server.configPath, (c) => {
    c.profiles.solo = [c.profiles.tester[1]];
  });
  await page.reload();
  await page.getByRole("button", { name: "Remove account go-2" }).click();
  const dlg = page.getByRole("dialog", { name: FIRST });
  await expect(dlg).toContainText("solo: choice 1 (opencode-go/deepseek-v4.1)");
  await expect(dlg).toContainText("solo has no other choice and is removed too");
  await expect(dlg).toContainText(LINE);
  const tester = readConfig(server.configPath).profiles.tester;
  await dlg.getByRole("button", { name: "Remove account and 2 choices", exact: true }).click();
  await expectConfig(server.configPath, (c) => Object.keys(c.profiles).sort(), ["coder", "tester"],
    "solo is gone with its only choice");
  await expectConfig(server.configPath, (c) => c.profiles.tester, [tester[0], tester[2]],
    "tester lost only its second choice");
  await expectConfig(server.configPath, (c) => Object.keys(c.accounts).includes("go-2"), false, "go-2 is gone");
});

// An account's Remove is the danger ghost. It rests half transparent and
// grey, and takes full opacity and its red while the pointer is over its
// row, or focus is inside it (owner, 2026-10-27).
test("an account's Remove rests dim and grey, red on hover or focus", async ({ page }) => {
  const btn = page.getByRole("button", { name: "Remove account go-2" });
  const look = () => btn.evaluate((el) => {
    const s = getComputedStyle(el);
    return `${s.opacity} ${s.filter}`;
  });
  await page.mouse.move(0, 0);
  await expect.poll(look).toBe("0.5 grayscale(1)");
  await rows(page).filter({ hasText: "go-2" }).hover();
  await expect.poll(look).toBe("1 none");
  await page.mouse.move(0, 0);
  await btn.focus();
  await expect.poll(look).toBe("1 none");
  expect(await btn.evaluate((el) => getComputedStyle(el).color)).toBe("rgb(110, 20, 20)");
});

// ---------- max used ----------
//
// Each row's Max used box shows the account's usage ceiling as "95%", or is
// empty with the placeholder "none" when it has none. Enter or leaving the
// box saves it (account.set field max_used), empty clears it, Escape puts
// the stored value back. A value the server refuses is toasted and the box
// shows the stored value again.

const maxBox = (page, name) => page.getByRole("textbox", { name: `Max used for ${name}`, exact: true });
const toasts = (page) => page.locator("#toasts");
const maxOf = (c) => c.accounts["claude-main"].max_used ?? null;

test("max used: none shows an empty box; 95 is saved and shown after a reload", async ({ page }) => {
  const box = maxBox(page, "claude-main");
  await expect(box).toHaveValue("");
  await expect(box).toHaveAttribute("placeholder", "none");
  await box.fill("95");
  await act(page, () => box.press("Enter"));
  await expectConfig(server.configPath, (c) => c.accounts["claude-main"],
    { vendor: "claude", config_dir: "~/.claude", max_used: 95 }, "max_used is in the file, the rest kept");
  await expect(box).toHaveValue("95%");
  await page.reload();
  await page.getByRole("link", { name: "Accounts", exact: true }).click();
  await expect(maxBox(page, "claude-main")).toHaveValue("95%");
  await expect(maxBox(page, "claude-spare")).toHaveValue("");
});

test("max used: emptying the box clears the ceiling", async ({ page }) => {
  handEdit(server.configPath, (c) => {
    c.accounts["claude-main"].max_used = 95;
  });
  await page.reload();
  const box = maxBox(page, "claude-main");
  await expect(box).toHaveValue("95%");
  await box.fill("");
  await act(page, () => box.press("Enter"));
  await expectConfig(server.configPath, (c) => "max_used" in c.accounts["claude-main"], false,
    "max_used is gone from the file");
  await expect(box).toHaveValue("");
  await expect(box).toHaveAttribute("placeholder", "none");
});

test("max used: leaving the box saves it; Escape puts the stored value back", async ({ page }) => {
  const box = maxBox(page, "claude-main");
  await box.fill("80%");
  await act(page, () => box.press("Tab"));
  await expectConfig(server.configPath, maxOf, 80, "leaving the box saved 80");
  await expect(box).toHaveValue("80%");
  const before = fs.readFileSync(server.configPath, "utf8");
  await box.fill("70");
  await box.press("Escape");
  await expect(box).toHaveValue("80%");
  await expect(box).toBeFocused();
  await box.press("Tab");
  expectUnchanged(server.configPath, before);
});

test("max used: a value out of 0–100 or not a number is refused and nothing changes", async ({ page }) => {
  handEdit(server.configPath, (c) => {
    c.accounts["claude-main"].max_used = 90;
  });
  await page.reload();
  const before = fs.readFileSync(server.configPath, "utf8");
  const box = maxBox(page, "claude-main");
  await expect(box).toHaveValue("90%");
  await box.fill("120");
  await act(page, () => box.press("Enter"));
  await expect(toasts(page)).toContainText(
    "Not applied. Account claude-main max used: 120 is outside 0–100%. config.json is unchanged.");
  await expect(box).toHaveValue("90%");
  expectUnchanged(server.configPath, before);
  await box.fill("abc");
  await act(page, () => box.press("Enter"));
  await expect(toasts(page)).toContainText(
    'Not applied. Account claude-main max used: "abc" is not a number. config.json is unchanged.');
  await expect(box).toHaveValue("90%");
  expectUnchanged(server.configPath, before);
});

// An account's ceiling shows on the Profiles tab, on the cards of its
// choices: next to the cap boxes, and after "No cap" on an uncapped one
// (which the ceiling now holds too).
test("max used shows on the account's choice cards", async ({ page }) => {
  const box = maxBox(page, "claude-main");
  await box.fill("95");
  await act(page, () => box.press("Enter"));
  await page.getByRole("link", { name: "Profiles", exact: true }).click();
  const card = (n) => page.getByRole("group", { name: `Choice ${n}`, exact: true });
  await expect(page.getByRole("link", { name: "coder", exact: true })).toHaveAttribute("aria-current", "true");
  await expect(card(1).getByText("Account max used 95%", { exact: true })).toBeVisible();
  await expect(card(4).getByText("No cap", { exact: true })).toBeVisible();
  await expect(card(4).getByText("Account max used 95%", { exact: true })).toBeVisible();
  await expect(card(2).getByText(/^Account max used/)).toHaveCount(0);
  await expect(card(3).getByText(/^Account max used/)).toHaveCount(0);
});
