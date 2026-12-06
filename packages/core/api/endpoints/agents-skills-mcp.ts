import { AppsSchema } from "../../mcp/apps";
import { AgentSchema, AgentListSchema, AgentPromptRevisionListSchema, AgentPromptRevisionSchema, AgentSmokeTestResultSchema, GenerateAgentDraftSchema, agentBody, generateAgentDraftBody } from "../../agents/schema";
import { MCPServerSchema, MCPServerListSchema, MCPOAuthStartResponseSchema, parseMCPServerResponse, AgentMCPBindingSchema, AgentMCPListSchema, AgentPrivateMCPServerSchema, AgentPrivateMCPListSchema, CreateMCPServerSchema, mcpBody } from "../../mcp/schema";
import { SkillListSchema, SkillDetailSchema, SkillFileSchema, SkillImportResultSchema, SkillRevisionListSchema, SkillRevisionSchema, AgentSkillListSchema, AgentSkillBindingSchema, CreateSkillFieldsSchema, skillFileBody, skillUploadBody } from "../../skills/schema";
import type { ApiClient } from "../client-contract";
import { type RequestContext, parseCreateInput } from "../request";
import { agentsPath, skillsPath, mcpServersPath, agentPath, skillPath, mcpServerPath, mcpServerOAuthStartPath, mcpServerOAuthDisconnectPath, agentSkillsPath, agentMCPPath, agentPrivateMCPPath, skillRevisionsPath, skillRevisionPath, agentPromptRevisionsPath, agentPromptRevisionPath } from "./paths";

/** Agents, skills and their bindings, and shared and agent-private MCP servers. */
export function agentSkillMCPEndpoints({ request }: RequestContext) {
  return {
    listAgents({ includeArchived } = {}, scope = {}) {
      return request(includeArchived === undefined ? agentsPath : `${agentsPath}?include_archived=${includeArchived}`, scope,
        data => AgentListSchema.parse(data));
    },
    getAgent(id, scope = {}) {
      return request(() => agentPath(id), scope, data => AgentSchema.parse(data));
    },
    enableChiefOfStaff(scope = {}) {
      return request(`${agentsPath}/chief-of-staff`, { ...scope, method: "POST" }, data => AgentSchema.parse(data));
    },
    createAgent(input) {
      return request(agentsPath, { method: "POST", body: agentBody(input) }, data => AgentSchema.parse(data));
    },
    updateAgent(id, input) {
      return request(() => agentPath(id), { method: "PATCH", body: agentBody(input) }, data => AgentSchema.parse(data));
    },
    archiveAgent(id) {
      return request(() => `${agentPath(id)}/archive`, { method: "POST" }, data => AgentSchema.parse(data));
    },
    restoreAgent(id) {
      return request(() => `${agentPath(id)}/restore`, { method: "POST" }, data => AgentSchema.parse(data));
    },
    listAgentPromptRevisions(agentId, scope = {}) {
      return request(() => agentPromptRevisionsPath(agentId), scope, data => AgentPromptRevisionListSchema.parse(data));
    },
    getAgentPromptRevision(agentId, revision, scope = {}) {
      return request(() => agentPromptRevisionPath(agentId, revision), scope, data => AgentPromptRevisionSchema.parse(data));
    },
    rollbackAgentPrompt(agentId, revision, scope = {}) {
      return request(() => `${agentPromptRevisionPath(agentId, revision)}/rollback`, { ...scope, method: "POST" },
        data => AgentSchema.parse(data));
    },
    generateAgentDraft(input) {
      return request(`${agentsPath}/generate`, { method: "POST", body: generateAgentDraftBody(input) },
        data => GenerateAgentDraftSchema.parse(data));
    },
    smokeTestAgent(agentId, scope = {}) {
      return request(() => `${agentPath(agentId)}/smoke-test`, { ...scope, method: "POST" },
        data => AgentSmokeTestResultSchema.parse(data));
    },
    listSkills(scope = {}) {
      return request(skillsPath, scope, data => SkillListSchema.parse(data));
    },
    getSkill(id, scope = {}) {
      return request(() => skillPath(id), scope, data => SkillDetailSchema.parse(data));
    },
    async createSkill(input) {
      const fields = parseCreateInput(CreateSkillFieldsSchema, input);
      return request(skillsPath, {
        method: "POST",
        body: { ...fields, auto_bind: input.autoBind, files: input.files?.map(skillFileBody) },
      }, data => SkillDetailSchema.parse(data));
    },
    updateSkill(id, { name, description, content, autoBind }) {
      return request(() => skillPath(id), { method: "PATCH", body: { name, description, content, auto_bind: autoBind } },
        data => SkillDetailSchema.parse(data));
    },
    deleteSkill(id) {
      return request(() => skillPath(id), { method: "DELETE" });
    },
    upsertSkillFile(id, input) {
      return request(() => `${skillPath(id)}/files`, {
        method: "PUT", body: { ...skillFileBody(input), create_only: input.createOnly ? true : undefined },
      }, data => SkillFileSchema.parse(data));
    },
    deleteSkillFile(id, path) {
      return request(() => `${skillPath(id)}/files?path=${encodeURIComponent(path)}`, { method: "DELETE" });
    },
    importSkillUpload(input) {
      return request(`${skillsPath}/import/upload`, { method: "POST", multipart: () => skillUploadBody(input) },
        data => SkillImportResultSchema.parse(data));
    },
    importSkillGitHub({ url, onConflict }) {
      return request(`${skillsPath}/import/github`, { method: "POST", body: { url, on_conflict: onConflict } },
        data => SkillImportResultSchema.parse(data));
    },
    importSkillRuntime({ runtimeId, candidateId, onConflict }) {
      return request(`${skillsPath}/import/runtime`, {
        method: "POST", body: { runtime_id: runtimeId, candidate_id: candidateId, on_conflict: onConflict },
      }, data => SkillImportResultSchema.parse(data));
    },
    refreshSkill(id) {
      return request(() => `${skillPath(id)}/refresh`, { method: "POST" }, data => SkillDetailSchema.parse(data));
    },
    listSkillRevisions(skillId, scope = {}) {
      return request(() => skillRevisionsPath(skillId), scope, data => SkillRevisionListSchema.parse(data));
    },
    getSkillRevision(skillId, revision, scope = {}) {
      return request(() => skillRevisionPath(skillId, revision), scope, data => SkillRevisionSchema.parse(data));
    },
    rollbackSkill(skillId, revision, scope = {}) {
      return request(() => `${skillRevisionPath(skillId, revision)}/rollback`, { ...scope, method: "POST" },
        data => SkillDetailSchema.parse(data));
    },
    listAgentSkills(agentId, scope = {}) {
      return request(() => agentSkillsPath(agentId), scope, data => AgentSkillListSchema.parse(data));
    },
    bindAgentSkill(agentId, skillId, enabled) {
      return request(() => `${agentSkillsPath(agentId)}/${encodeURIComponent(skillId)}`, { method: "PUT", body: { enabled } },
        data => AgentSkillBindingSchema.parse(data));
    },
    unbindAgentSkill(agentId, skillId) {
      return request(() => `${agentSkillsPath(agentId)}/${encodeURIComponent(skillId)}`, { method: "DELETE" });
    },
    listApps(scope = {}) {
      return request("/api/apps", scope, data => AppsSchema.parse(data));
    },
    addCatalogApp(id, input, scope = {}) {
      return request(() => `/api/apps/catalog/${encodeURIComponent(id)}`, { ...scope, method: "POST", body: input }, data => MCPServerSchema.parse(data));
    },
    startPersonalApp(id, shared, scope = {}) {
      return request(() => `/api/apps/${encodeURIComponent(id)}/personal/start`, { ...scope, method: "POST", body: { allow_shared_machines: shared } }, data => MCPOAuthStartResponseSchema.parse(data));
    },
    startTeamApp(id, scope = {}) {
      return request(() => mcpServerOAuthStartPath(id), { ...scope, method: "POST", body: { return_to: "apps" } }, data => MCPOAuthStartResponseSchema.parse(data));
    },
    setPersonalAppMachine(id, shared, scope = {}) {
      return request(() => `/api/apps/${encodeURIComponent(id)}/personal`, { ...scope, method: "PATCH", body: { allow_shared_machines: shared } });
    },
    disconnectPersonalApp(id, scope = {}) {
      return request(() => `/api/apps/${encodeURIComponent(id)}/personal`, { ...scope, method: "DELETE" });
    },
    listMCPServers(scope = {}) {
      return request(mcpServersPath, scope, data => MCPServerListSchema.parse(data));
    },
    async createMCPServer(input) {
      const config = parseCreateInput(CreateMCPServerSchema, input);
      return request(mcpServersPath, { method: "POST", body: mcpBody(config) }, data => MCPServerSchema.parse(data));
    },
    updateMCPServer(id, input) {
      return request(() => mcpServerPath(id), { method: "PATCH", body: mcpBody(input) }, data => MCPServerSchema.parse(data));
    },
    deleteMCPServer(id) {
      return request(() => mcpServerPath(id), { method: "DELETE" });
    },
    startMCPOAuth(id, scope = {}) {
      return request(
        () => mcpServerOAuthStartPath(id),
        { ...scope, method: "POST" },
        data => MCPOAuthStartResponseSchema.parse(data),
      );
    },
    disconnectMCPOAuth(id, scope = {}) {
      return request(
        () => mcpServerOAuthDisconnectPath(id),
        { ...scope, method: "POST" },
        data => parseMCPServerResponse(data),
      );
    },
    listAgentMCPServers(agentId, scope = {}) {
      return request(() => agentMCPPath(agentId), scope, data => AgentMCPListSchema.parse(data));
    },
    bindAgentMCP(agentId, mcpServerId, enabled, accountScope) {
      return request(() => `${agentMCPPath(agentId)}/${encodeURIComponent(mcpServerId)}`, { method: "PUT", body: { enabled, account_scope: accountScope } },
        data => AgentMCPBindingSchema.parse(data));
    },
    unbindAgentMCP(agentId, mcpServerId) {
      return request(() => `${agentMCPPath(agentId)}/${encodeURIComponent(mcpServerId)}`, { method: "DELETE" });
    },
    listAgentPrivateMCPServers(agentId, scope = {}) {
      return request(() => agentPrivateMCPPath(agentId), scope, data => AgentPrivateMCPListSchema.parse(data));
    },
    async createAgentPrivateMCP(agentId, input) {
      const config = parseCreateInput(CreateMCPServerSchema, input);
      return request(() => agentPrivateMCPPath(agentId), {
        method: "POST", body: { ...mcpBody(config), enabled: input.enabled },
      }, data => AgentPrivateMCPServerSchema.parse(data));
    },
    updateAgentPrivateMCP(agentId, id, input) {
      return request(() => `${agentPrivateMCPPath(agentId)}/${encodeURIComponent(id)}`, {
        method: "PATCH", body: { ...mcpBody(input), enabled: input.enabled },
      }, data => AgentPrivateMCPServerSchema.parse(data));
    },
    deleteAgentPrivateMCP(agentId, id) {
      return request(() => `${agentPrivateMCPPath(agentId)}/${encodeURIComponent(id)}`, { method: "DELETE" });
    },
  } satisfies Partial<ApiClient>;
}
