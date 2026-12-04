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
