import type { voiceAndSuggestionMessages } from "../voice-and-suggestions";

export const voiceAndSuggestionMessagesEn = {
  chatFollowUpGroupLabel: "Suggested follow-ups",
  chatFollowUpPreviewHeading: "Full prompt to send",
  chatFollowUpSendAria: "Send follow-up immediately: {label}",
  chatFollowUpEditAria: "Insert into composer to edit: {label}",
  voiceDictationStart: "Start voice dictation",
  voiceDictationStop: "Stop voice dictation",
  voiceDictationListening: "Listening...",
  voiceDictationUnsupported: "Voice dictation is not supported in this browser",
  voiceDictationPermissionDenied: "Microphone permission denied. Please allow access in browser settings.",
  voiceDictationNoSpeech: "No speech detected. Please try again.",
  voiceDictationErrorGeneric: "Voice dictation failed. Please try again.",
  voiceVocabButton: "Vocab",
  voiceVocabPopoverLabel: "Workspace voice vocabulary",
  voiceVocabHint: "Locally normalizes workspace terms; never sent to third parties",
  voiceVocabInputPlaceholder: "Add custom term (e.g. Baton, Nuclei)",
  voiceVocabAdd: "Add",
  voiceVocabEmpty: "No custom vocabulary terms yet",
  voiceVocabRemoveAria: "Remove term {term}",
} satisfies Record<keyof typeof voiceAndSuggestionMessages, string>;
