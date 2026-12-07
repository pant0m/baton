import { ApiError } from "@baton/core";
import { cleanup, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { setup } from "../test-support";
import { LoadFeedback, type LoadQuery } from "./load-feedback";

afterEach(cleanup);

function failed(error: unknown): LoadQuery {
  return { isPending: false, isError: true, isFetching: false, error, refetch: vi.fn().mockResolvedValue(undefined) };
}
const apiError = (status: number, code: string) => new ApiError("failed", { status, code });
const back = { href: "/acme/issues", label: "Back to issues" };

test.each([[404, "not_found"], [403, "forbidden"]])("a %i load failure offers the way back instead of a retry", (status, code) => {
  setup(<LoadFeedback queries={[failed(apiError(status, code))]} back={back} />);
  expect(screen.getByRole("alert")).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("retry") })).toBeNull();
  expect(screen.getByRole("link", { name: back.label }).getAttribute("href")).toBe(back.href);
});

test.each([[500, "internal"], [502, "bad_gateway"]])("a %i load failure keeps the retry", (status, code) => {
  const query = failed(apiError(status, code));
  setup(<LoadFeedback queries={[query]} back={back} />);
  screen.getByRole("button", { name: t("retry") }).click();
  expect(query.refetch).toHaveBeenCalledOnce();
  expect(screen.queryByRole("link", { name: back.label })).toBeNull();
});

test("a network failure keeps the retry, and retry skips the queries that cannot recover", () => {
  const network = failed(new TypeError("fetch failed"));
  const missing = failed(apiError(404, "not_found"));
  setup(<LoadFeedback queries={[missing, network]} />);
  screen.getByRole("button", { name: t("retry") }).click();
  expect(network.refetch).toHaveBeenCalledOnce();
  expect(missing.refetch).not.toHaveBeenCalled();
});
