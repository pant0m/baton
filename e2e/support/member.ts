import { expect, type Page } from "@playwright/test";
import { account, signUp } from "./browser";
import { controlStack } from "./control";

export async function joinAsMember(page: Page, workspace: { id: string; slug: string }) {
  const person = account();
  await signUp(page, person);
  const response = await page.request.get("/api/me");
  expect(response.status()).toBe(200);
  const { user } = await response.json() as { user: { id: string; name: string; email: string } };
  expect(user.email).toBe(person.email);
  await controlStack(`member ${workspace.id} ${user.id}`);
  await page.goto(`/${workspace.slug}/issues`);
  await expect(page).toHaveURL(`/${workspace.slug}/issues`);
  return user;
}
