import type { catalogSlices, MessageKey } from "../zh";
import { agentMessagesEn } from "./agents";
import { chatMessagesEn } from "./chats";
import { collabMessagesEn } from "./collab";
import { commonMessagesEn } from "./common";
import { docMessagesEn } from "./docs";
import { wakeupEditorCopyEn } from "./issue-wakeup-editor";
import { issueMessagesEn } from "./issues";
import { issuePropertyMessagesEn } from "./issue-properties";
import { projectMessagesEn } from "./projects";
import { richMediaMessagesEn } from "./rich-media";
import { runMessagesEn } from "./runs";
import { settingsMessagesEn } from "./settings-and-runtimes";
import { squadMessagesEn } from "./squads";
import { usageMessagesEn } from "./usage";
import { viewMessagesEn } from "./views";
import { voiceAndSuggestionMessagesEn } from "./voice-and-suggestions";

export const englishCatalogSlices = {
  common: commonMessagesEn,
  docs: docMessagesEn,
  issues: issueMessagesEn,
  projects: projectMessagesEn,
  richMedia: richMediaMessagesEn,
  agents: agentMessagesEn,
  runs: runMessagesEn,
  settings: settingsMessagesEn,
  collab: collabMessagesEn,
  chats: chatMessagesEn,
  squads: squadMessagesEn,
  usage: usageMessagesEn,
  views: viewMessagesEn,
  voiceAndSuggestions: voiceAndSuggestionMessagesEn,
  issueWakeupEditor: wakeupEditorCopyEn,
  issueProperties: issuePropertyMessagesEn,
} satisfies { [Slice in keyof typeof catalogSlices]: Record<keyof (typeof catalogSlices)[Slice], string> };

export const english: Record<MessageKey, string> = {
  ...commonMessagesEn, ...docMessagesEn, ...issueMessagesEn, ...projectMessagesEn, ...richMediaMessagesEn, ...agentMessagesEn,
  ...runMessagesEn, ...settingsMessagesEn, ...collabMessagesEn, ...chatMessagesEn, ...squadMessagesEn, ...usageMessagesEn,
  ...viewMessagesEn, ...voiceAndSuggestionMessagesEn, ...wakeupEditorCopyEn, ...issuePropertyMessagesEn,
};
