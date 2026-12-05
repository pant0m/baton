import { describe, expect, test } from "vitest";
import { delimitedTable, delimiterFor, parseDelimited, toTsv } from "./delimited-text";

describe("parseDelimited", () => {
  test.each([
    ["plain fields", "a,b\nc,d\n", [["a", "b"], ["c", "d"]]],
    ["CRLF and a missing final line break", "a,b\r\nc,d", [["a", "b"], ["c", "d"]]],
    ["quoted delimiters, quotes and line breaks", '"a, b","say ""hi""","two\nlines"\n', [["a, b", 'say "hi"', "two\nlines"]]],
    ["empty fields", ",a,,\n", [["", "a", "", ""]]],
    ["an empty quoted field", '"",x\n', [["", "x"]]],
    ["a quote inside an unquoted field", 'a"b,c\n', [['a"b', "c"]]],
    ["a byte order mark", "﻿name,count\n", [["name", "count"]]],
    ["text cut inside a quoted field", 'a,"unfinished\nfield', [["a", "unfinished\nfield"]]],
    ["a blank line", "a\n\nb\n", [["a"], [""], ["b"]]],
    ["empty text", "", []],
  ])("%s", (_name, text, records) => {
    expect(parseDelimited(text, ",")).toEqual(records);
  });

  test("splits tab-separated text and leaves commas alone", () => {
    expect(parseDelimited("name\tnote\nalpha\t\"x\ty\", z\n", "\t")).toEqual([["name", "note"], ["alpha", "x\ty, z"]]);
  });
});

test("delimiterFor picks tab for TSV files", () => {
  expect(delimiterFor("data.TSV")).toBe("\t");
  expect(delimiterFor("data.csv")).toBe(",");
});

test("delimitedTable pads rows to the widest record and drops blank lines", () => {
  expect(delimitedTable("name,count\nalpha,1,extra\n\nbeta\n", ",")).toEqual({
    header: ["name", "count", ""],
    rows: [["alpha", "1", "extra"], ["beta", "", ""]],
  });
  expect(delimitedTable("", ",")).toEqual({ header: [], rows: [] });
});

test("toTsv flattens tabs and line breaks inside cells", () => {
  expect(toTsv([["name", "note"], ["alpha", "two\r\nlines\tand tab"]])).toBe("name\tnote\nalpha\ttwo lines and tab");
});
