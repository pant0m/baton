import { expect, test } from "vitest";
import { formatAttachmentInsertion } from "./draft-uploads";

const link = "![chart.png](/api/attachments/image)";
const delimiter = "| Left | Right |\n| :--- | ---: |";
const row = delimiter + "\n| 1 | 2 |";

test.each([
  [delimiter, "", "\n\n" + link],
  [row + " \t", "", "\n\n" + link],
  [row, "\nMore text", "\n\n" + link + "\n"],
  [row, "\r\n\r\nMore text", "\n\n" + link],
  [row + "\n", "", "\n" + link],
  [row + "\r\n", "", "\n" + link],
  [row + "\n\n", "", link],
  ["", "", link],
  ["See ", "for details", link],
  ["Prose ending in a pipe |", "", link],
  ["| Left | Right |\n| --- | missing |\n| 1 | 2 |", "", link],
  [delimiter + "\n| 1 | ", "", link],
  [delimiter + "\n| 1 | ", " |", link],
  [delimiter + "\n| 1 \\| 2 | ", "", link],
  [delimiter + "\n| 1 | 2 \\|", "", link],
  [delimiter + "\nUnrelated prose\nLeft | Right |", "", link],
  [delimiter + "\n| 1 | 2 | extra |", "", "\n\n" + link],
  ["> | A | B |\n> | --- | --- |\n> | 1 | 2 |", "", "\n\n" + link],
  ["```md\n" + row, "", link],
])("formats an attachment between %j and %j", (before, after, expected) => {
  expect(formatAttachmentInsertion(before, after, link)).toBe(expected);
});
