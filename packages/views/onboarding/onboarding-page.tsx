"use client";

import {
  ApiError, deriveIssuePrefix, isValidIssuePrefix, isValidSlug,
  paths, slugify, useCreateWorkspaceMutation, useUpdateNameMutation, type User, type Workspace,
} from "@baton/core";
import { Badge, Button, Callout, Checkbox, Field, Input, LogoutIcon } from "@baton/ui";
import { useId, useState, type FormEvent } from "react";
import { formatDateTimeShort, t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useLastWorkspace } from "../platform/last-workspace";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useOnboardingGuide } from "../platform/onboarding-guide";
import { BrandLockup } from "../shared/brand-lockup";
import { errorMessage } from "../shared/error-message";
import { RetryCallout } from "../shared/load-feedback";
import { personalInviteRole, usePersonalInvites } from "../shared/personal-invites";
import { createStarterIssues } from "./starter-issues";

const journeyStages = [
  { key: "workspace", title: "onboardingStage1Title", body: "onboardingStage1Body", active: true },
  { key: "runtime", title: "onboardingStage2Title", body: "onboardingStage2Body", active: false },
  { key: "agent", title: "onboardingStage3Title", body: "onboardingStage3Body", active: false },
  { key: "task", title: "onboardingStage4Title", body: "onboardingStage4Body", active: false },
] as const;

export function OnboardingPage() {
  useLanguage();
  const { me } = useAuth();
  return <WorkspaceForm key={me.user.id} user={me.user} workspaces={me.workspaces} />;
}

type FormField = "personalName" | "workspaceName" | "slug" | "issuePrefix";
type FormErrors = Partial<Record<FormField | "form", string>>;

function WorkspaceForm({ user, workspaces }: { user: User; workspaces: readonly Workspace[] }) {
  const api = useApi();
  const invitations = usePersonalInvites(user.id);
  const { logout } = useAuth();
  const lastWorkspace = useLastWorkspace();
  const { reset } = useOnboardingGuide();
  const { replace } = useNavigation();
  const lastSlug = lastWorkspace.getState().slug;
  const returnWorkspace = workspaces.find(item => item.slug === lastSlug) ?? workspaces[0];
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
      reset(workspace.id);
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

  return (
    <main className="mx-auto grid w-full max-w-4xl gap-6 px-5 py-10 sm:py-16">
      <header className="flex flex-wrap items-center justify-between gap-3 rounded-panel border border-divider bg-surface px-4 py-2.5 shadow-(--shadow-card)">
        <div className="flex min-w-0 flex-wrap items-center gap-2.5">
          <BrandLockup className="mr-1.5" />
          <Badge tone="info">{t("onboardingWelcomeBadge")}</Badge>
          <span className="truncate text-caption text-muted">{t("onboardingSignedInAs", { email: user.email })}</span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {returnWorkspace && (
            <NavigationLink
              href={paths.workspace(returnWorkspace.slug)}
              variant="title"
              className="inline-flex min-h-8 items-center rounded-control border border-divider bg-surface-subtle/60 px-3 py-1 text-caption font-medium text-ink transition-colors hover:border-border-strong hover:bg-surface-subtle"
            >
              {t("onboardingBackToWorkspace")}
            </NavigationLink>
          )}
          <Button variant="ghost" size="sm" loading={logout.isPending} onClick={() => logout.mutate()}>
            <LogoutIcon />
            {t("logout")}
          </Button>
        </div>
      </header>
      {logout.isError && <Callout tone="warning" role="alert">{errorMessage(logout.error)}</Callout>}

      {(invitations.invites.length > 0 || invitations.query.isError || invitations.error) && (
        <section aria-label={t("personalInvitesTitle")} className="grid gap-3 rounded-panel border border-divider bg-surface px-5 py-4">
          <div className="flex items-center gap-2">
            <h2 className="text-heading font-semibold">{t("personalInvitesTitle")}</h2>
            {invitations.invites.length > 0 && <Badge tone="info" className="tabular-nums">{invitations.invites.length}</Badge>}
          </div>
          {invitations.query.isError && <RetryCallout message={errorMessage(invitations.query.error)} retrying={invitations.query.isFetching}
            onRetry={() => { void invitations.query.refetch(); }} />}
          {invitations.error && <Callout tone="warning" role="alert">{invitations.error}</Callout>}
          <ul className="divide-y divide-divider">
            {invitations.invites.map(invite => (
              <li key={invite.id} className="flex flex-wrap items-center justify-between gap-3 py-2">
                <div className="grid min-w-0 gap-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium wrap-anywhere">{invite.workspaceName}</span>
                    <Badge tone="neutral">{personalInviteRole(invite)}</Badge>
                  </div>
                  {invite.inviterName && <span className="text-caption text-muted">{t("inviteInvitedBy", { inviter: invite.inviterName })}</span>}
                  <time dateTime={invite.expiresAt} className="text-caption tabular-nums text-muted">
                    {t("inviteExpiresLabel", { time: formatDateTimeShort(invite.expiresAt) })}
                  </time>
                </div>
                <div role="group" aria-label={invite.workspaceName} className="flex gap-2">
                  <Button variant="secondary" size="sm" disabled={invitations.busy} onClick={() => void invitations.accept(invite.id)}>{t("inviteAccept")}</Button>
                  <Button variant="ghost" size="sm" disabled={invitations.busy} onClick={() => invitations.decline(invite.id)}>{t("inviteDecline")}</Button>
                </div>
              </li>
            ))}
          </ul>
        </section>
      )}

      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)]">
        <div className="grid gap-4 rounded-panel border border-divider bg-surface-subtle/50 p-6">
          <div className="grid gap-1.5">
            <h2 className="text-heading font-semibold tracking-tight text-ink">{t("onboardingWelcomeTitle")}</h2>
            <p className="text-caption leading-relaxed text-muted">{t("onboardingWelcomeIntro")}</p>
          </div>
          <ol aria-label={t("onboardingRoadmapLabel")} className="grid gap-2.5">
            {journeyStages.map((stage) => (
              <li
                key={stage.key}
                aria-current={stage.active ? "step" : undefined}
                className={`grid gap-1 rounded-control border p-3 ${
                  stage.active
                    ? "border-action bg-surface shadow-xs"
                    : "border-divider/80 bg-surface/60"
                }`}
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className={`text-control font-semibold ${stage.active ? "text-ink" : "text-ink/85"}`}>
                    {t(stage.title)}
                  </span>
                  {stage.active && <Badge tone="info">{t("onboardingStageCurrent")}</Badge>}
                </div>
                <p className="text-caption leading-relaxed text-muted">{t(stage.body)}</p>
              </li>
            ))}
          </ol>
        </div>

        <div className="grid gap-5 rounded-panel border border-divider bg-surface p-6 shadow-(--shadow-card) sm:p-8">
          <h1 className="text-title font-semibold tracking-tight">{t("workspaceSetup")}</h1>
          {createdSlug ? (
            <>
              <Callout tone="warning" role="status">{t("starterIssuesFailed")}</Callout>
              <Button autoFocus onClick={() => replace(paths.workspace(createdSlug))}>{t("openBoard")}</Button>
            </>
          ) : (
            <form className="grid gap-4" onSubmit={submit}>
              {errors.form && <Callout tone="warning" role="alert">{errors.form}</Callout>}
              <Field label={t("personalName")} error={errors.personalName}>
                {(props) => <Input {...props} required autoFocus={!personalName.trim()} autoComplete="name" value={personalName} disabled={pending}
                  onChange={(event) => { setPersonalName(event.target.value); setErrors({}); }} />}
              </Field>
              <Field label={t("workspaceName")} error={errors.workspaceName}>
                {(props) => <Input {...props} required autoFocus={Boolean(personalName.trim())} value={workspaceName} disabled={pending}
                  onChange={(event) => { setWorkspaceName(event.target.value); setErrors({}); }} />}
              </Field>
              <Field label={t("slug")} error={errors.slug}
                hint={workspaceName.trim() && !slug && !autoSlug ? t("slugEnglish") : undefined}>
                {(props) => <Input {...props} value={slug} disabled={pending}
                  onChange={(event) => { setSlugEdit(event.target.value); setErrors({}); }} />}
              </Field>
              <Field label={t("issuePrefix")} error={errors.issuePrefix}
                hint={isValidIssuePrefix(prefix) ? t("issueIdentifierPreview", { identifier: `${prefix}-1` }) : undefined}>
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
          )}
        </div>
      </div>
    </main>
  );
}
