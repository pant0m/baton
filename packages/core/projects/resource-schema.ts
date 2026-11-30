import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

export const VerificationCheckSchema = z.object({
  name: z.string(),
  command: z.string(),
  timeout_seconds: z.number().int().nonnegative().nullish().transform((value) => value ?? 0),
  when: z.string().nullish().transform((value) => value ?? ""),
}).transform(({ timeout_seconds, ...check }) => ({
  ...check,
  timeoutSeconds: timeout_seconds,
}));

export const VerificationPolicySchema = z.object({
  checks: z.array(VerificationCheckSchema).nullish().transform((checks) => checks ?? []),
  max_repair_attempts: z.number().int().nonnegative().nullish().transform((value) => value ?? 0),
  block_on_failure: z.boolean().nullish().transform((value) => value ?? false),
}).transform(({ checks, max_repair_attempts, block_on_failure }) => ({
  checks,
  maxRepairAttempts: max_repair_attempts,
  blockOnFailure: block_on_failure,
}));

export type VerificationCheck = z.infer<typeof VerificationCheckSchema>;
export type VerificationPolicy = z.infer<typeof VerificationPolicySchema>;

export interface VerificationCheckInput {
  name: string;
  command: string;
  timeoutSeconds?: number;
  when?: string;
}

export interface VerificationPolicyInput {
  checks: readonly VerificationCheckInput[];
  maxRepairAttempts?: number;
  blockOnFailure?: boolean;
}

export function verificationPolicyBody(policy: VerificationPolicyInput | null) {
  if (policy === null) return null;
  return {
    checks: policy.checks.map((check) => ({
      name: check.name,
      command: check.command,
      ...(check.timeoutSeconds !== undefined ? { timeout_seconds: check.timeoutSeconds } : {}),
      ...(check.when !== undefined ? { when: check.when } : {}),
    })),
    ...(policy.maxRepairAttempts !== undefined ? { max_repair_attempts: policy.maxRepairAttempts } : {}),
    ...(policy.blockOnFailure !== undefined ? { block_on_failure: policy.blockOnFailure } : {}),
  };
}

const resourceFields = z.object({
  id: z.string(),
  project_id: z.string(),
  label: z.string(),
  position: z.number().int(),
  verification_policy: VerificationPolicySchema.nullish(),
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
]).transform(({ project_id, verification_policy, created_by, created_at, updated_at, ...resource }) => ({
  ...resource,
  projectId: project_id,
  ...(verification_policy ? { verificationPolicy: verification_policy } : {}),
  createdBy: created_by,
  createdAt: created_at,
  updatedAt: updated_at,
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
export type AddProjectResourceInput = { label?: string; verificationPolicy?: VerificationPolicyInput | null } & (
  | { kind: "repository"; ref: { url: string; gitRef?: string; autoPr?: boolean; baseBranch?: string } }
  | { kind: "local_directory"; ref: { machineId: string; path: string; mode?: WritableDirectoryMode; dockerImage?: string; autoPr?: boolean; baseBranch?: string } }
);
export type UpdateProjectResourceInput = {
  label?: string;
  position?: number;
  verificationPolicy?: VerificationPolicyInput | null;
  ref?:
    | { gitRef?: string; mode?: never; dockerImage?: never; autoPr?: boolean; baseBranch?: string }
    | { mode?: WritableDirectoryMode; dockerImage?: string; gitRef?: never; autoPr?: boolean; baseBranch?: string };
};

export function addProjectResourceBody(input: AddProjectResourceInput) {
  return {
    kind: input.kind,
    label: input.label,
    ...(input.verificationPolicy !== undefined ? { verification_policy: verificationPolicyBody(input.verificationPolicy) } : {}),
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

export function updateProjectResourceBody({ ref, label, position, verificationPolicy }: UpdateProjectResourceInput) {
  return {
    ref: ref && {
      git_ref: ref.gitRef,
      mode: ref.mode,
      docker_image: ref.dockerImage,
      auto_pr: ref.autoPr,
      base_branch: ref.baseBranch,
    },
    label,
    position,
    ...(verificationPolicy !== undefined ? { verification_policy: verificationPolicyBody(verificationPolicy) } : {}),
  };
}

export type ProjectResourceList = z.infer<typeof ProjectResourceListSchema> & { truncated: boolean };
