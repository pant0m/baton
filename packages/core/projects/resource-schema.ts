import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

const resourceFields = z.object({
  id: z.string(),
  project_id: z.string(),
  label: z.string(),
  position: z.number().int(),
  created_by: z.string(),
  created_at: timestamp,
  updated_at: timestamp,
});
const shipRefFields = {
  auto_pr: z.boolean().nullish(),
  base_branch: z.string().nullish(),
};
function mapShipRef({ auto_pr, base_branch }: { auto_pr?: boolean | null; base_branch?: string | null }) {
  return {
    autoPr: auto_pr ?? false,
    ...(base_branch ? { baseBranch: base_branch } : {}),
  };
}

const repositoryRef = z.object({ url: z.string(), git_ref: z.string().nullish(), ...shipRefFields })
  .transform(({ url, git_ref, auto_pr, base_branch }) => ({
    url,
    gitRef: git_ref ?? null,
    ...mapShipRef({ auto_pr, base_branch }),
  }));
const directoryMode = withUnknown(["in_place", "worktree", "docker_worktree"]);
const directoryRef = z.object({
  machine_id: z.string(),
  path: z.string(),
  mode: directoryMode,
  docker_image: z.string().nullish(),
  ...shipRefFields,
}).transform(({ machine_id, docker_image, auto_pr, base_branch, ...ref }) => ({
  ...ref,
  machineId: machine_id,
  ...(docker_image ? { dockerImage: docker_image } : {}),
  ...mapShipRef({ auto_pr, base_branch }),
}));

export const ProjectResourceSchema = z.union([
  resourceFields.extend({ kind: z.literal("repository"), ref: repositoryRef }),
  resourceFields.extend({ kind: z.literal("local_directory"), ref: directoryRef }),
  resourceFields.extend({
    kind: z.string().refine(kind => kind !== "repository" && kind !== "local_directory")
      .transform((): "unknown" => "unknown"),
    ref: z.record(z.string(), z.unknown()),
  }),
]).transform(({ project_id, created_by, created_at, updated_at, ...resource }) => ({
  ...resource, projectId: project_id, createdBy: created_by, createdAt: created_at, updatedAt: updated_at,
}));

export const ProjectResourceListSchema = z.object({
  resources: z.array(z.unknown()).transform(resources => resources.flatMap(resource => {
    const parsed = ProjectResourceSchema.safeParse(resource);
    return parsed.success ? [parsed.data] : [];
  })),
});

export type ProjectResource = z.infer<typeof ProjectResourceSchema>;
export type LocalDirectoryMode = z.infer<typeof directoryMode>;
type WritableDirectoryMode = Exclude<LocalDirectoryMode, "unknown">;
export type AddProjectResourceInput = { label?: string } & (
  | { kind: "repository"; ref: { url: string; gitRef?: string; autoPr?: boolean; baseBranch?: string } }
  | { kind: "local_directory"; ref: { machineId: string; path: string; mode?: WritableDirectoryMode; dockerImage?: string; autoPr?: boolean; baseBranch?: string } }
);
export type UpdateProjectResourceInput = {
  label?: string;
  position?: number;
  ref?:
    | { gitRef?: string; mode?: never; dockerImage?: never; autoPr?: boolean; baseBranch?: string }
    | { mode?: WritableDirectoryMode; dockerImage?: string; gitRef?: never; autoPr?: boolean; baseBranch?: string };
};

export function addProjectResourceBody(input: AddProjectResourceInput) {
  return {
    kind: input.kind, label: input.label,
    ref: input.kind === "repository" ? {
      url: input.ref.url,
      git_ref: input.ref.gitRef,
      auto_pr: input.ref.autoPr,
      base_branch: input.ref.baseBranch,
    } : {
      machine_id: input.ref.machineId,
      path: input.ref.path,
      mode: input.ref.mode,
      docker_image: input.ref.dockerImage,
      auto_pr: input.ref.autoPr,
      base_branch: input.ref.baseBranch,
    },
  };
}

export type ProjectResourceList = z.infer<typeof ProjectResourceListSchema> & { truncated: boolean };
