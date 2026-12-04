export function detectBrowserTimezone(): string | null {
  try {
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone?.trim();
    return tz && tz.length > 0 ? tz : null;
  } catch {
    return null;
  }
}
