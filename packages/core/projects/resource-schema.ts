import { z } from "zod";
import { timestamp } from "../api/work-fields";

const resourceFields = z.object({
  id: z.string(),
  project_id: z.string(),
  label: z.string(),
  position: z.number().int(),
  created_by: z.string(),
  created_at: timestamp,
  updated_at: timestamp,
});
const repositoryRef = z.object({ url: z.string(), git_ref: z.string().optional() })
  .transform(({ url, git_ref }) => git_ref === undefined ? { url } : { url, gitRef: git_ref });
const directoryMode = z.enum(["in_place", "worktree"]);
const directoryRef = z.object({ machine_id: z.string(), path: z.string(), mode: directoryMode })
  .transform(({ machine_id, ...ref }) => ({ ...ref, machineId: machine_id }));

export const ProjectResourceSchema = z.discriminatedUnion("kind", [
  resourceFields.extend({ kind: z.literal("repository"), ref: repositoryRef })
    .transform(({ project_id, created_by, created_at, updated_at, ...resource }) => ({
      ...resource, projectId: project_id, createdBy: created_by, createdAt: created_at, updatedAt: updated_at,
    })),
  resourceFields.extend({ kind: z.literal("local_directory"), ref: directoryRef })
    .transform(({ project_id, created_by, created_at, updated_at, ...resource }) => ({
      ...resource, projectId: project_id, createdBy: created_by, createdAt: created_at, updatedAt: updated_at,
    })),
]);

export const ProjectResourceListSchema = z.object({ resources: z.array(ProjectResourceSchema) });

export type ProjectResource = z.infer<typeof ProjectResourceSchema>;
export type LocalDirectoryMode = z.infer<typeof directoryMode>;
export type AddProjectResourceInput = { label?: string } & (
  | { kind: "repository"; ref: { url: string; gitRef?: string } }
  | { kind: "local_directory"; ref: { machineId: string; path: string; mode?: LocalDirectoryMode } }
);
export type UpdateProjectResourceInput = {
  label?: string;
  position?: number;
  ref?: { gitRef: string; mode?: never } | { mode: LocalDirectoryMode; gitRef?: never };
};

export function addProjectResourceBody(input: AddProjectResourceInput) {
  return {
    kind: input.kind, label: input.label,
    ref: input.kind === "repository" ? { url: input.ref.url, git_ref: input.ref.gitRef } : {
      machine_id: input.ref.machineId, path: input.ref.path, mode: input.ref.mode,
    },
  };
}
