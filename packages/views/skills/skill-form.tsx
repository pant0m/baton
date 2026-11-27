import { useCreateSkillMutation, useUpdateSkillMutation, type SkillDetail } from "@baton/core";
import { Button, Callout, Dialog, Field, Input, Textarea } from "@baton/ui";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";

export function SkillForm({ skill, onClose }: { skill?: SkillDetail; onClose: () => void }) {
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
        const input = {
          name: String(form.get("name")).trim(),
          description: String(form.get("description")),
          content: String(form.get("content")),
        };
        if (skill) update.mutate({ id: skill.id, input }, { onSuccess: onClose });
        else create.mutate(input, { onSuccess: onClose });
      }}>
        <fieldset disabled={mutation.isPending} className="grid min-w-0 gap-4">
          <Field label={t("skillName")}>
            {control => <Input {...control} autoFocus name="name" required defaultValue={skill?.name} />}
          </Field>
          <Field label={t("agentDescription")}>
            {control => <Textarea {...control} name="description" defaultValue={skill?.description} />}
          </Field>
          <Field label={t("skillContent")}>
            {control => <Textarea {...control} name="content" rows={8} required defaultValue={skill?.content}
              className="font-mono" />}
          </Field>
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
