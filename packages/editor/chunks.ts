// Delimiters are ASCII. The same scanner accepts UTF-16 strings and a
// one-code-unit-per-byte representation of arbitrary binary input.
export function splitChunks(source: string): string[] {
  const chunks: string[] = [];
  let start = 0,
    seen = false,
    gap = false,
    fence = "";
  for (let offset = 0; offset < source.length; ) {
    const lf = source.indexOf("\n", offset);
    const end = lf === -1 ? source.length : lf;
    const line = source.slice(offset, end).replace(/\r$/, "");
    if (!fence && /^[ \t]*$/.test(line)) {
      gap = seen;
    } else {
      if (gap) {
        chunks.push(source.slice(start, offset));
        start = offset;
      }
      seen = true;
      gap = false;
      const run = /^ {0,3}(`{3,}|~{3,})/.exec(line);
      if (run && !fence) fence = run[1]!;
      else if (
        run &&
        run[1]!.startsWith(fence) &&
        /^[ \t]*$/.test(line.slice(run[0].length))
      )
        fence = "";
    }
    offset = end + 1;
  }
  if (start < source.length) chunks.push(source.slice(start));
  return chunks;
}
