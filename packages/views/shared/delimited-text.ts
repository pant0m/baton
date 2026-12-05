/**
 * Splits CSV or TSV text into records of fields with RFC 4180 quoting: a field that starts with a double quote may
 * hold delimiters, line breaks and doubled quotes. Text cut off inside a quoted field ends that field.
 */
export function parseDelimited(text: string, delimiter: string): string[][] {
  const source = text.startsWith("﻿") ? text.slice(1) : text;
  const records: string[][] = [];
  let record: string[] = [];
  let field = "";
  let quoted = false;
  let fieldStart = true;
  for (let i = 0; i < source.length; i++) {
    const char = source[i]!;
    if (quoted) {
      if (char !== '"') field += char;
      else if (source[i + 1] === '"') {
        field += '"';
        i++;
      } else quoted = false;
      continue;
    }
    if (char === '"' && fieldStart) {
      quoted = true;
      fieldStart = false;
    } else if (char === delimiter) {
      record.push(field);
      field = "";
      fieldStart = true;
    } else if (char === "\n" || char === "\r") {
      if (char === "\r" && source[i + 1] === "\n") i++;
      record.push(field);
      records.push(record);
      record = [];
      field = "";
      fieldStart = true;
    } else {
      field += char;
      fieldStart = false;
    }
  }
  if (!fieldStart || record.length > 0) {
    record.push(field);
    records.push(record);
  }
  return records;
}

/** The delimiter of a delimited file: tab for `.tsv`, comma otherwise. */
export function delimiterFor(filename: string) {
  return filename.trim().toLowerCase().endsWith(".tsv") ? "\t" : ",";
}

/** A header row and body rows padded to the widest record. Blank lines are dropped. */
export function delimitedTable(text: string, delimiter: string): { header: string[]; rows: string[][] } {
  const records = parseDelimited(text, delimiter).filter(record => record.length > 1 || record[0] !== "");
  const width = records.reduce((widest, record) => Math.max(widest, record.length), 0);
  const pad = (record: readonly string[]) => Array.from({ length: width }, (_, i) => record[i] ?? "");
  const [header = [], ...rows] = records;
  return { header: pad(header), rows: rows.map(pad) };
}

/** Tab-separated text for pasting into a spreadsheet; tabs and line breaks inside cells become spaces. */
export function toTsv(rows: readonly (readonly string[])[]): string {
  return rows.map(row => row.map(cell => cell.replace(/[\t\r\n]+/gu, " ")).join("\t")).join("\n");
}
