import { agentMessages } from "./agents";
import { chatMessages } from "./chats";
import { collabMessages } from "./collab";
import { commonMessages } from "./common";
import { docMessages } from "./docs";
import { issueMessages } from "./issues";
import { issuePropertyMessages } from "./issue-properties";
import { projectMessages } from "./projects";
import { wakeupEditorCopy } from "./issue-wakeup-editor";
import { richMediaMessages } from "./rich-media";
import { runMessages } from "./runs";
import { settingsMessages } from "./settings-and-runtimes";
import { squadMessages } from "./squads";
import { usageMessages } from "./usage";
import { viewMessages } from "./views";
import { voiceAndSuggestionMessages } from "./voice-and-suggestions";

/** Domain slices of the zh-CN catalog. Each key must live in exactly one slice. */
export const catalogSlices = {
  common: commonMessages,
  docs: docMessages,
  issues: issueMessages,
  projects: projectMessages,
  richMedia: richMediaMessages,
  agents: agentMessages,
  runs: runMessages,
  settings: settingsMessages,
  collab: collabMessages,
  chats: chatMessages,
  squads: squadMessages,
  usage: usageMessages,
  views: viewMessages,
  voiceAndSuggestions: voiceAndSuggestionMessages,
  issueWakeupEditor: wakeupEditorCopy,
  issueProperties: issuePropertyMessages,
} as const;

type Slices = typeof catalogSlices;
type SliceName = keyof Slices;

/** Keys that appear in more than one slice; a non-empty result fails the assertion below at compile time. */
type DuplicateKeys = {
  [A in SliceName]: { [B in Exclude<SliceName, A>]: Extract<keyof Slices[A], keyof Slices[B]> }[Exclude<SliceName, A>]
}[SliceName];

type AssertNoDuplicateKeys<Duplicates extends never> = Duplicates;
export type CatalogDuplicateKeys = AssertNoDuplicateKeys<DuplicateKeys>;

export const zh: Readonly<typeof commonMessages & typeof docMessages & typeof issueMessages & typeof projectMessages
  & typeof richMediaMessages & typeof agentMessages & typeof runMessages & typeof settingsMessages & typeof collabMessages
  & typeof chatMessages & typeof squadMessages & typeof usageMessages & typeof viewMessages
  & typeof voiceAndSuggestionMessages & typeof wakeupEditorCopy & typeof issuePropertyMessages> = Object.freeze({
  ...commonMessages, ...docMessages, ...issueMessages, ...projectMessages, ...richMediaMessages, ...agentMessages, ...runMessages,
  ...settingsMessages, ...collabMessages, ...chatMessages, ...squadMessages, ...usageMessages, ...viewMessages,
  ...voiceAndSuggestionMessages, ...wakeupEditorCopy, ...issuePropertyMessages,
});

export type MessageKey = keyof typeof zh;
