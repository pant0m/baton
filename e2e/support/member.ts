import { expect, type Page } from "@playwright/test";
import { account, signUp } from "./browser";
import { controlStack } from "./control";

export async function joinAsMember(page: Page, workspace: { id: string; slug: string }, ownerPage?: Page) {
  const person = account();
  await signUp(page, person);
  const response = await page.request.get("/api/me");
  expect(response.status()).toBe(200);
  const { user } = await response.json() as { user: { id: string; name: string; email: string } };
  expect(user.email).toBe(person.email);
  if (ownerPage) {
    // Join through the invite API so connected workspace tabs receive member:changed
    // and invalidate cached member queries instead of relying on out-of-band DB inserts.
    const ownerCsrf = (await ownerPage.context().cookies(ownerPage.url())).find(cookie => cookie.name === "baton_csrf");
    if (!ownerCsrf) throw new Error("Missing owner CSRF cookie");
    const inviteRes = await ownerPage.request.post("/api/workspace/invites", {
      data: { email: user.email, role: "member" },
      headers: { "X-Workspace-ID": workspace.id, "X-CSRF-Token": ownerCsrf.value },
    });
    expect(inviteRes.status()).toBe(201);
    const { invite_url: inviteUrl } = await inviteRes.json() as { invite_url: string };
    const token = new URL(inviteUrl).pathname.split("/").at(-1);
    if (!token) throw new Error(`Missing invite token in ${inviteUrl}`);
    const memberCsrf = (await page.context().cookies(page.url())).find(cookie => cookie.name === "baton_csrf");
    if (!memberCsrf) throw new Error("Missing member CSRF cookie");
    const acceptRes = await page.request.post(`/api/invites/${encodeURIComponent(token)}/accept`, {
      headers: { "X-CSRF-Token": memberCsrf.value },
    });
    expect(acceptRes.status()).toBe(200);
  } else {
    await controlStack(`member ${workspace.id} ${user.id}`);
  }
  await page.goto(`/${workspace.slug}/issues`);
  await expect(page).toHaveURL(`/${workspace.slug}/issues`);
  return user;
}
