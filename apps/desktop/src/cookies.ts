export function getCsrfToken(): string | null {
  if (typeof document === "undefined") return null;
  const key = "baton_csrf=";
  const cookie = document.cookie
    .split(";")
    .map((part) => part.trim())
    .find((part) => part.startsWith(key));
  return cookie?.slice(key.length) || null;
}
