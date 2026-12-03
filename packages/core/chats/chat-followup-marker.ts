const followUpMarkerStart = "<baton-followups";

export function hideChatFollowUpMarker(text: string): string {
  const markerIndex = text.indexOf(followUpMarkerStart);
  if (markerIndex !== -1) return text.slice(0, markerIndex).trimEnd();

  const tailStart = text.lastIndexOf("<");
  if (tailStart !== -1 && followUpMarkerStart.startsWith(text.slice(tailStart))) {
    return text.slice(0, tailStart).trimEnd();
  }

  return text;
}
