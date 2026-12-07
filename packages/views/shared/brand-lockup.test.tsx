import { cleanup, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { activateLanguage, t } from "../i18n";
import { setup } from "../test-support";
import { BrandLockup } from "./brand-lockup";
import { FormPage } from "./form-page";

afterEach(cleanup);

test("the brand lockup is one image named after the product in the interface language", async () => {
  setup(<BrandLockup />);
  const brand = screen.getByRole("img", { name: t("appName") });
  expect(brand.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");

  await activateLanguage("en");
  try {
    expect(await screen.findByRole("img", { name: "Baton" })).toBe(brand);
  } finally {
    await activateLanguage("zh-CN");
  }
});

test("form pages show the brand above their heading", () => {
  setup(<FormPage title="Sign in"><p>body</p></FormPage>);
  const brand = screen.getByRole("img", { name: t("appName") });
  const heading = screen.getByRole("heading", { level: 1, name: "Sign in" });
  expect(brand.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});
