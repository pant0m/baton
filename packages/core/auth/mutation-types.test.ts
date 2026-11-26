import { expectTypeOf, test } from "vitest";
import {
  useCreateTokenMutation,
  useCreateWorkspaceMutation,
  useUpdateNameMutation,
  useVerifyCodeMutation,
  type User,
} from "../index";

test("mutation data retains the API result types", () => {
  expectTypeOf<ReturnType<typeof useCreateWorkspaceMutation>["data"]>().toEqualTypeOf<{
    id: string;
    name: string;
    slug: string;
    issuePrefix: string;
    role: "owner" | "admin" | "member";
  } | undefined>();
  expectTypeOf<ReturnType<typeof useUpdateNameMutation>["data"]>().toEqualTypeOf<User | undefined>();
  expectTypeOf<ReturnType<typeof useCreateTokenMutation>["data"]>().toEqualTypeOf<{
    id: string;
    name: string;
    prefix: string;
    token: string;
    expiresAt: string | null;
    createdAt: string;
  } | undefined>();
  expectTypeOf<ReturnType<typeof useVerifyCodeMutation>["data"]>().toEqualTypeOf<{
    user: User;
    isNew: boolean;
  } | undefined>();
});
