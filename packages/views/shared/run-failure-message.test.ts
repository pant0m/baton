import { afterEach, expect, test } from "vitest";
import { activateLanguage } from "../i18n";
import { runFailureMessage, runFailureReason } from "./run-failure-message";

afterEach(async () => {
  await activateLanguage("zh-CN");
});

const named = [
  ["run failed (the model is not available in the runtime's CLI)",
    "运行失败：运行时的 CLI 无法使用所配置的模型。请在智能体设置中从模型列表选择，或更新 CLI。",
    "Run failed: The runtime's CLI can't use the configured model. Pick one from the agent's model list or update the CLI."],
  ["run failed (the thinking level is not available for the model)",
    "运行失败：所选模型不支持所配置的思考级别。请在智能体设置中换一个级别。",
    "Run failed: The model doesn't support the configured thinking level. Choose another level in the agent's settings."],
  ["run failed (the model did not respond in time; check the model name and the provider, then retry)",
    "运行失败：模型未能及时响应。请检查模型名称和上游服务，然后手动重试。",
    "Run failed: The model didn't respond in time. Check the model name and the provider's service, then retry by hand."],
  ["run failed (the conversation no longer fits the model's context window)",
    "运行失败：对话已超出模型的上下文窗口。下一次运行会从新会话开始；如果仍然失败，请开启新对话或缩短请求。",
    "Run failed: The conversation no longer fits in the model's context window. The next run starts a fresh session; if it fails again, start a new chat or shorten the request."],
  ["run failed (the model provider refused the content)",
    "运行失败：模型服务商拒绝了这些内容。",
    "Run failed: The model provider refused the content."],
  [`run failed (model "grok-9" is not available in Grok on build-mac)`,
    "运行失败：Grok（build-mac）无法使用模型“grok-9”。请在智能体设置中从模型列表选择，或更新 CLI。",
    "Run failed: Grok on build-mac can't use the model “grok-9”. Pick one from the agent's model list or update the CLI."],
  [`run failed (thinking level "max" is not available for model "opus" in Claude Code on Alice's Mac (2))`,
    "运行失败：Claude Code（Alice's Mac (2)）上的模型“opus”不支持思考级别“max”。请在智能体设置中换一个级别。",
    "Run failed: The model “opus” in Claude Code on Alice's Mac (2) doesn't support the thinking level “max”. Choose another level in the agent's settings."],
] as const;

test.each(named)("names the failure %s in Chinese and English", async (message, chinese, english) => {
  expect(runFailureMessage(message)).toBe(chinese);
  await activateLanguage("en");
  expect(runFailureMessage(message)).toBe(english);
});

test("the failure reason drops the shared prefix", () => {
  expect(runFailureReason(`run failed (model "grok-9" is not available in Grok on build-mac)`, "permanent"))
    .toBe("Grok（build-mac）无法使用模型“grok-9”。请在智能体设置中从模型列表选择，或更新 CLI。");
});

// A newer server may send a failure this client does not know; it shows as sent, never as a blank.
test("an unknown failure text from a newer server stays readable", () => {
  expect(runFailureMessage("run failed (a failure this client has not heard of)")).toBe("run failed (a failure this client has not heard of)");
  expect(runFailureReason("run failed (a failure this client has not heard of)", "permanent")).toBe("run failed (a failure this client has not heard of)");
});
