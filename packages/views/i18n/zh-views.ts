import { format } from "./index";

export const zhViews = {
  viewMenu: "视图",
  viewMenuActive: "视图：{name}",
  viewMenuModified: "视图：{name}（已修改）",
  viewMine: "我的视图",
  viewShared: "共享给工作区的视图",
  viewSharedBy: "{name} · {owner}",
  viewCurrent: "当前视图",
  viewSave: "保存当前视图…",
  viewSaveAsNew: "另存为新视图…",
  viewSaveAsMine: "另存为我的视图…",
  viewUpdate: "更新视图",
  viewRename: "重命名…",
  viewShare: "共享给工作区",
  viewCopyLink: "复制链接",
  viewDelete: "删除视图…",
  viewLeave: "不使用视图",
  viewLoadFailed: "视图加载失败，点击重试",
  viewSaveTitle: "保存视图",
  viewRenameTitle: "重命名视图",
  viewDeleteTitle: "删除视图",
  viewName: "视图名称",
  viewNameHint: "最多 60 个字符。",
  viewNameRequired: "请填写视图名称。",
  viewNameInvalid: "视图名称需为 1 到 60 个字符，且不能换行。",
  viewNameTaken: "这一页已经有你保存的同名视图，请换一个名称。",
  viewShareHint: "共享后，工作区成员可以通过链接打开这个视图。视图只保存筛选条件，每个人看到的是自己按这些条件查到的任务。",
  viewDeleteConfirm: "删除视图「{name}」？已经发出去的链接将无法再打开。当前页面的筛选不会改变。",
  viewLimit: "每人最多保存 50 个视图，请先删除不用的视图。",
  viewFiltersRejected: "当前筛选里有已经不存在或无法保存的条件，请调整后再保存。",
  viewUnavailable: "视图不存在或未共享。页面显示的是你在这个浏览器里原有的筛选。",
  viewStaleFilters: "视图「{name}」里的{items}条件指向已经不存在的内容，已忽略。",
  viewStaleProject: "项目",
  viewStaleAssignee: "负责人",
  viewStaleLabel: "标签",
  viewStaleStatus: "状态",
  viewStaleSeparator: "、",
  viewLinkCopied: "已复制视图「{name}」的链接。",
  viewLinkCopiedPrivate: "已复制视图「{name}」的链接。这个视图还没有共享，其他成员打开链接会看到「视图不存在或未共享」。",
  viewLinkCopyFailed: "无法写入剪贴板，请手动复制：{url}",
  viewSaved: "已保存视图「{name}」。",
  viewUpdated: "已更新视图「{name}」。",
  viewDeleted: "已删除视图「{name}」。",
} as const;

export type ViewMessageKey = keyof typeof zhViews;

export function tViews(key: ViewMessageKey): string {
  return zhViews[key];
}

export function formatViews(key: ViewMessageKey, values: Readonly<Record<string, string | number>>): string {
  return format(zhViews[key], values);
}
