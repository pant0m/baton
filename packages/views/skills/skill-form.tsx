import { useState } from "react";
import { useCreateSkillMutation, useUpdateSkillMutation, type SkillDetail } from "@baton/core";
import { Button, Callout, Checkbox, Dialog, Field, Input, Textarea } from "@baton/ui";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";

export function SkillForm({ skill: initialSkill, onClose }: { skill?: SkillDetail; onClose: () => void }) {
  const [skill] = useState(initialSkill);
  const [errors, setErrors] = useState<{ name?: string; description?: string }>({});
  const api = useApi();
  const { id } = useWorkspace();
  const create = useCreateSkillMutation(api, id);
  const update = useUpdateSkillMutation(api, id);
  const mutation = skill ? update : create;
  return (
    <Dialog title={t(skill ? "skillEdit" : "skillCreate")} busy={mutation.isPending} onClose={onClose}>
      <form onSubmit={event => {
        event.preventDefault();
        const form = new FormData(event.currentTarget);
        const autoBind = form.get("autoBind") === "on";
        const input = {
          name: String(form.get("name")).trim(),
          description: String(form.get("description")),
          content: String(form.get("content")),
        };
        const nameChanged = input.name !== skill?.name;
        const descriptionChanged = input.description !== skill?.description.replace(/\r\n?/g, "\n");
        const contentChanged = input.content !== skill?.content.replace(/\r\n?/g, "\n");
        const autoBindChanged = autoBind !== (skill?.autoBind ?? false);
        const name = nameChanged && (input.name.length > 64 || !/^[a-z0-9]+(?:-[a-z0-9]+)*$/u.test(input.name))
          ? t("skillNameInvalid") : undefined;
        const description = descriptionChanged && (!input.description.trim() || [...input.description].length > 1024 ||
          input.description.includes("\0")) ? t("skillDescriptionInvalid") : undefined;
        setErrors({ name, description });
        if (name || description) return;
        if (!skill) {
          create.mutate(autoBind ? { ...input, autoBind: true } : input, { onSuccess: onClose });
        } else if (nameChanged || descriptionChanged || contentChanged || autoBindChanged) {
          update.mutate({ id: skill.id, input: {
            name: nameChanged ? input.name : undefined,
            description: descriptionChanged ? input.description : undefined,
            content: contentChanged ? input.content : undefined,
            autoBind: autoBindChanged ? autoBind : undefined,
          } }, { onSuccess: onClose });
        } else onClose();
      }}>
        <fieldset disabled={mutation.isPending} className="grid min-w-0 gap-4">
          <Field label={t("skillName")} error={errors.name}>
            {control => <Input {...control} autoFocus name="name" aria-required defaultValue={skill?.name} />}
          </Field>
          <Field label={t("agentDescription")} error={errors.description}>
            {control => <Textarea {...control} name="description" aria-required defaultValue={skill?.description} />}
          </Field>
          <Field label={t("skillContent")}>
            {control => <Textarea {...control} name="content" rows={8} required defaultValue={skill?.content}
              className="font-mono" />}
          </Field>
          <label className="flex cursor-pointer items-start gap-2.5 rounded-control border border-divider bg-canvas p-3">
            <span className="mt-0.5 flex">
              <Checkbox name="autoBind" defaultChecked={skill?.autoBind ?? false} />
            </span>
            <span className="grid gap-0.5">
              <span className="font-medium text-ink">{t("skillAutoBindLabel")}</span>
              <span className="text-caption text-muted">{t("skillAutoBindHint")}</span>
            </span>
          </label>
          {mutation.isError && <Callout tone="warning" role="alert">{errorMessage(mutation.error)}</Callout>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" loading={mutation.isPending}>{t("save")}</Button>
            <Button variant="ghost" onClick={onClose}>{t("cancel")}</Button>
          </div>
        </fieldset>
      </form>
    </Dialog>
  );
}
