import { t } from "../i18n";

export function imProviderLabel(provider: string): string {
  switch (provider.toLowerCase()) {
    case "weixin":
      return t("agentSettingsChannelProviderWeixin");
    case "feishu":
      return t("imProviderFeishu");
    case "wecom":
      return t("imProviderWecom");
    case "dingtalk":
      return t("imProviderDingtalk");
    case "telegram":
      return t("imProviderTelegram");
    case "slack":
      return t("imProviderSlack");
    default:
      return provider;
  }
}
