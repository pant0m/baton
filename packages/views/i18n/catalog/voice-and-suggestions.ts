export const voiceAndSuggestionMessages = {
  chatFollowUpGroupLabel: "后续追问建议",
  chatFollowUpPreviewHeading: "将发送的完整提示词",
  chatFollowUpSendAria: "直接发送追问：{label}",
  chatFollowUpEditAria: "填入输入框编辑：{label}",

  voiceDictationStart: "开始语音听写",
  voiceDictationStop: "停止语音听写",
  voiceDictationListening: "正在听写…",
  voiceDictationUnsupported: "当前浏览器不支持语音听写",
  voiceDictationPermissionDenied: "麦克风权限被拒绝，请在浏览器设置中允许访问",
  voiceDictationNoSpeech: "未检测到语音，请重试",
  voiceDictationErrorGeneric: "语音听写出错，请重试",

  voiceVocabButton: "词表",
  voiceVocabPopoverLabel: "工作区语音词表",
  voiceVocabHint: "本地纠错专有名词，不会上传至第三方",
  voiceVocabInputPlaceholder: "添加专有词（如 Baton、Nuclei）",
  voiceVocabAdd: "添加",
  voiceVocabEmpty: "暂无自定义词条",
  voiceVocabRemoveAria: "移除词条 {term}",
} as const;

export type VoiceAndSuggestionMessageKey = keyof typeof voiceAndSuggestionMessages;

export const voiceAndSuggestionMessagesEn: Readonly<Record<VoiceAndSuggestionMessageKey, string>> = Object.freeze({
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
});
