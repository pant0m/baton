import { renderToStaticMarkup } from "react-dom/server";
import { expect, test } from "vitest";
import { Markdown } from "./markdown";

function renderMarkdown(source: string) {
  return renderToStaticMarkup(<Markdown source={source} slug="acme" members={[]} />);
}

test.each([
  ["**名称：**文案助手", "<strong>名称：</strong>文案助手"],
  ["**任务尚未关闭。**我尝试重试", "<strong>任务尚未关闭。</strong>我尝试重试"],
  ["请**「先核验」**再提交", "请<strong>「先核验」</strong>再提交"],
  ["これは*「引用」*です", "これは<em>「引用」</em>です"],
  ["**결과：**완료", "<strong>결과：</strong>완료"],
])("renders CJK emphasis in %s", (source, expected) => {
  expect(renderMarkdown(source)).toContain(`<p>${expected}</p>`);
});

test.each([
  ["\\*\\*名称：\\*\\*文案助手", "**名称：**文案助手"],
  ["`**名称：**文案助手`", "**名称：**文案助手"],
  ["```text\n**任务尚未关闭。**我尝试\n```", "**任务尚未关闭。**我尝试"],
  ["**名称：文案助手", "**名称：文案助手"],
  ["foo**bar!**baz", "foo**bar!**baz"],
])("keeps literal delimiters in %s", (source, expected) => {
  const html = renderMarkdown(source);
  expect(html).toContain(expected);
  expect(html).not.toMatch(/<(?:em|strong)>/u);
});
