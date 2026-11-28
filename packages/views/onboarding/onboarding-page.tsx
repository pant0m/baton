"use client";

import {
  ApiError, deriveIssuePrefix, isValidIssuePrefix, isValidSlug,
  paths, slugify, useCreateWorkspaceMutation, useUpdateNameMutation, type User,
} from "@baton/core";
import { Button, Callout, Checkbox, Field, Input } from "@baton/ui";
import { useId, useState, type FormEvent } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useAuth } from "../layout/auth-guard";
import { FormPage } from "../layout/form-page";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";
import { createStarterIssues } from "./starter-issues";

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
  const [starterIssues, setStarterIssues] = useState(true);
  // Set when the workspace exists but its starter issues could not all be created.
  const [createdSlug, setCreatedSlug] = useState<string>();
  const starterHintId = useId();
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
      if (starterIssues) {
        try {
          await createStarterIssues(api, workspace.id);
        } catch {
          setCreatedSlug(workspace.slug);
          return;
        }
      }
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
      setPending(false);
    }
  }

  if (createdSlug) {
    return (
      <FormPage title={t("workspaceSetup")}>
        <Callout tone="warning" role="status">{t("starterIssuesFailed")}</Callout>
        <Button autoFocus onClick={() => replace(paths.workspace(createdSlug))}>{t("openBoard")}</Button>
      </FormPage>
    );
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
        <Field label={t("issuePrefix")} error={errors.issuePrefix}
          hint={isValidIssuePrefix(prefix) ? format(t("issueIdentifierPreview"), { identifier: `${prefix}-1` }) : undefined}>
          {(props) => <Input {...props} value={prefix} disabled={pending}
            onChange={(event) => { setPrefixEdit(event.target.value); setErrors({}); }} />}
        </Field>
        <div className="grid gap-1 rounded-control border border-divider bg-surface-subtle/60 p-3">
          <label className="flex items-center gap-2 font-medium">
            <Checkbox checked={starterIssues} disabled={pending} aria-describedby={starterHintId}
              onChange={(event) => setStarterIssues(event.target.checked)} />
            {t("starterIssues")}
          </label>
          <p id={starterHintId} className="text-caption text-muted">{t("starterIssuesHint")}</p>
        </div>
        <Button type="submit" loading={pending}>{t("createWorkspace")}</Button>
      </form>
    </FormPage>
  );
}
