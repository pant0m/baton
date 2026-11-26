"use client";

import {
  ApiError, deriveIssuePrefix, isValidIssuePrefix, isValidSlug,
  paths, slugify, useCreateWorkspaceMutation, useUpdateNameMutation, type User,
} from "@baton/core";
import { Button, Callout, Field, Input } from "@baton/ui";
import { useState, type FormEvent } from "react";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { useAuth } from "../layout/auth-guard";
import { FormPage } from "../layout/form-page";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";

export function OnboardingPage() {
  const { me } = useAuth();
  return <WorkspaceForm key={me.user.id} user={me.user} />;
}

type FormField = "personalName" | "workspaceName" | "slug" | "issuePrefix";
type FormErrors = Partial<Record<FormField | "form", string>>;

function WorkspaceForm({ user }: { user: User }) {
  const api = useApi();
  const { replace } = useNavigation();
  const updateName = useUpdateNameMutation(api);
  const createWorkspace = useCreateWorkspaceMutation(api);
  const [personalName, setPersonalName] = useState(user.name);
  const [workspaceName, setWorkspaceName] = useState("");
  const [slugEdit, setSlugEdit] = useState<string>();
  const [prefixEdit, setPrefixEdit] = useState<string>();
  const [errors, setErrors] = useState<FormErrors>({});
  const [pending, setPending] = useState(false);
  const autoSlug = slugify(workspaceName);
  const slug = slugEdit ?? autoSlug;
  const prefix = prefixEdit ?? deriveIssuePrefix(slug);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    const localErrors: FormErrors = {};
    if (!isValidSlug(slug)) localErrors.slug = !slug && !autoSlug ? t("slugEnglish") : t("slugInvalid");
    if (!isValidIssuePrefix(prefix)) localErrors.issuePrefix = t("issuePrefixInvalid");
    setErrors(localErrors);
    if (Object.keys(localErrors).length > 0) return;

    setPending(true);
    let nameUpdate = personalName.trim() !== user.name;
    try {
      if (nameUpdate) await updateName.mutateAsync(personalName.trim());
      nameUpdate = false;
      const workspace = await createWorkspace.mutateAsync({ name: workspaceName.trim(), slug, issuePrefix: prefix });
      replace(paths.workspace(workspace.slug));
    } catch (cause) {
      let field: FormField | "form" = "form";
      if (cause instanceof ApiError) {
        if (cause.code === "slug_taken") field = "slug";
        if (cause.code === "validation") {
          if (cause.field === "name") field = nameUpdate ? "personalName" : "workspaceName";
          if (cause.field === "slug") field = "slug";
          if (cause.field === "issue_prefix") field = "issuePrefix";
        }
      }
      setErrors({ [field]: errorMessage(cause) });
    } finally {
      setPending(false);
    }
  }

  return (
    <FormPage title={t("workspaceSetup")}>
      <form className="grid gap-4" onSubmit={submit}>
        {errors.form && <Callout tone="warning" role="alert">{errors.form}</Callout>}
        <Field label={t("personalName")} error={errors.personalName}>
          {(props) => <Input {...props} required autoComplete="name" value={personalName} disabled={pending}
            onChange={(event) => { setPersonalName(event.target.value); setErrors({}); }} />}
        </Field>
        <Field label={t("workspaceName")} error={errors.workspaceName}>
          {(props) => <Input {...props} required value={workspaceName} disabled={pending}
            onChange={(event) => { setWorkspaceName(event.target.value); setErrors({}); }} />}
        </Field>
        <Field label={t("slug")} error={errors.slug}
          hint={workspaceName.trim() && !slug && !autoSlug ? t("slugEnglish") : undefined}>
          {(props) => <Input {...props} value={slug} disabled={pending}
            onChange={(event) => { setSlugEdit(event.target.value); setErrors({}); }} />}
        </Field>
        <Field label={t("issuePrefix")} error={errors.issuePrefix}>
          {(props) => <Input {...props} value={prefix} disabled={pending}
            onChange={(event) => { setPrefixEdit(event.target.value); setErrors({}); }} />}
        </Field>
        <Button type="submit" loading={pending}>{t("createWorkspace")}</Button>
      </form>
    </FormPage>
  );
}
